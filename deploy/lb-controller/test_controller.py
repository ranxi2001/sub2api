import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch
import uuid

from controller import Controller, inventory
import node


class ControllerTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.cfg = {'site_id': 'demo', 'readiness_lb_confirmed': True, 'nodes': [{'id': 'a', 'role': 'full'}, {'id': 'b', 'role': 'gateway'}, {'id': 'c', 'role': 'gateway'}]}
        self.c = Controller(self.cfg, Path(self.tmp.name))
        self.addCleanup(self.c.db.close)

    def submit(self, **overrides):
        p = {'id': str(uuid.uuid4()), 'kind': 'drain', 'node_ids': ['b'], **overrides}
        with patch('threading.Thread.start'):
            return self.c.submit(p)

    def test_duplicate_submission_reuses_task_and_conflicting_payload_is_rejected(self):
        task = self.submit()
        with patch('threading.Thread.start') as start:
            again = self.c.submit({k: task[k] for k in ('id', 'kind', 'node_ids')})
            self.assertEqual(task['id'], again['id'])
            start.assert_not_called()
        with self.assertRaisesRegex(ValueError, 'task_id_conflict'):
            self.c.submit({'id': task['id'], 'kind': 'resume', 'node_ids': ['b']})
        with self.assertRaisesRegex(ValueError, 'site_task_already_running'):
            self.submit(node_ids=['c'])

    def test_last_ready_node_is_not_drained(self):
        task = self.submit()
        self.c.refresh = lambda: None
        calls = []
        def remote(n, action, args=None):
            calls.append((n, action))
            return {'ready': n == 'b'}
        self.c.remote = remote
        self.c.perform(task)
        self.assertEqual(task['state'], 'failed')
        self.assertEqual(task['error'], 'no_other_ready_node')
        self.assertFalse(any(action == 'drain' for _, action in calls))

    def test_cancel_request_cannot_be_overwritten_by_older_worker_state(self):
        task = self.submit()
        self.c.cancel(task['id'])
        task['state'] = 'preparing'
        self.c.save(task)
        self.assertTrue(self.c.tasks()[0]['cancel_requested'])

    def test_restart_marks_work_interrupted_and_never_replays_install(self):
        task = self.submit()
        self.c.db.close()
        self._cleanups.pop()
        other = Controller(self.cfg, Path(self.tmp.name))
        self.addCleanup(other.db.close)
        self.assertEqual(other.tasks()[0]['state'], 'interrupted')
        self.assertEqual(other.tasks()[0]['id'], task['id'])

    def test_failed_install_recovers_current_node_and_stops_rest(self):
        task = self.submit(kind='upgrade', node_ids=['b', 'c'], version='2.3.4')
        self.c.refresh = lambda: None
        events = []
        healthy = {'ready': True, 'health': True, 'traffic_control': True, 'maintenance': False, 'active_requests': 0, 'version': '2.3.3', 'commit': 'a'*40, 'database': {'ok': True}, 'redis': {'ok': True}}
        state = {k: dict(healthy) for k in ('a','b','c')}
        def remote(n, action, args=None):
            events.append((n, action))
            if action=='snapshot': return state[n]
            if action=='drain': state[n]['maintenance']=True; state[n]['ready']=False
            if action=='install': raise RuntimeError('upgrade_startup_unhealthy')
            if action=='resume': state[n]['maintenance']=False; state[n]['ready']=True
            return {}
        self.c.remote = remote
        def catalog(v): return {'version': v, 'commit': 'b'*40 if v=='2.3.4' else 'a'*40, 'assets': {'amd64': {'url': 'fixture', 'sha256': 'c'*64}}}
        with patch('controller.release', side_effect=catalog): self.c.perform(task)
        self.assertEqual(task['state'], 'failed')
        self.assertEqual(task['recovery'], 'restored')
        self.assertIn(('b','recover'), events)
        self.assertNotIn(('c','drain'), events)
        self.assertLess(events.index(('c','stage')), events.index(('b','drain')))

    def test_successful_rollout_verifies_each_gateway_before_full_node(self):
        task = self.submit(kind='upgrade', node_ids=['a', 'b'], version='2.3.4')
        self.c.refresh = lambda: None
        events = []
        state = {n: {'ready': True, 'health': True, 'traffic_control': True, 'maintenance': False, 'active_requests': 0, 'version': '2.3.3', 'commit': 'a'*40, 'database': {'ok': True}, 'redis': {'ok': True}} for n in ('a','b','c')}
        def remote(n, action, args=None):
            events.append((n,action))
            if action=='snapshot': return state[n]
            if action=='drain': state[n].update(maintenance=True,ready=False)
            if action=='install': state[n].update(version='2.3.4',commit='b'*40)
            if action=='resume': state[n].update(maintenance=False,ready=True)
            return {}
        self.c.remote = remote
        def catalog(v): return {'version':v,'commit':'b'*40 if v=='2.3.4' else 'a'*40,'assets':{'amd64':{}}}
        with patch('controller.release',side_effect=catalog): self.c.perform(task)
        self.assertEqual(task['state'],'complete')
        self.assertLess(events.index(('a','stage')),events.index(('b','drain')))
        self.assertLess(events.index(('b','resume')),events.index(('a','drain')))

    def test_interrupted_task_blocks_new_mutations_until_live_reconciliation(self):
        task = self.submit()
        task['state'] = 'interrupted'
        self.c.save(task)
        with self.assertRaisesRegex(ValueError, 'interrupted_task_requires_reconciliation'):
            self.submit(node_ids=['c'])
        self.c.remote = lambda *args: {'health': True, 'ready': True, 'maintenance': False, 'mutation_in_progress': True}
        with self.assertRaisesRegex(ValueError, 'node_requires_manual_recovery'):
            self.c.reconcile(task['id'])
        self.c.remote = lambda *args: {'health': True, 'ready': True, 'maintenance': False, 'mutation_in_progress': False, 'commit': 'a'*40}
        self.c.reconcile(task['id'])
        self.assertTrue(self.submit(node_ids=['c'])['id'])

    def test_capacity_control_requires_explicit_external_lb_configuration(self):
        self.cfg['readiness_lb_confirmed'] = False
        with self.assertRaisesRegex(ValueError, 'external_readiness_check_not_confirmed'):
            self.submit()

    def test_foreign_nodes_and_arbitrary_task_arguments_are_rejected(self):
        with self.assertRaisesRegex(ValueError, 'invalid_target_nodes'): self.submit(node_ids=['foreign'])
        with self.assertRaisesRegex(ValueError, 'unexpected_task_fields'): self.submit(command='reboot')


class WorkerTests(unittest.TestCase):
    def test_official_download_hosts_only(self):
        node.validate_url('https://github.com/ranxi2001/sub2api/releases/download/v1.2.3/a.tar.gz')
        for url in ('http://github.com/a', 'https://github.com.attacker.test/a', 'https://u:p@github.com/a', 'https://127.0.0.1/a', 'https://github.com:8443/a'):
            with self.assertRaises(RuntimeError): node.validate_url(url)

    def test_legacy_nodes_cannot_receive_drain_signals(self):
        with patch('node.probe', return_value={'traffic_control': False}), patch('node.run') as run:
            with self.assertRaisesRegex(RuntimeError, 'traffic_control_not_supported'):
                node.maintenance({}, True)
            run.assert_not_called()

    def test_pin_preserves_migration_list_and_is_valid_json(self):
        with tempfile.TemporaryDirectory() as tmp:
            p = Path(tmp)/'manifest.json'
            before = {'binary_sha256':'a'*64, 'migrations':{'migration.sql':'b'*64}, 'legacy_names':['legacy.sql']}
            p.write_text(json.dumps(before))
            node.change_pin({'migration_manifest':str(p)},'a'*64,'c'*64)
            self.assertEqual(json.loads(p.read_text()), {**before,'binary_sha256':'c'*64})
            with self.assertRaisesRegex(RuntimeError,'migration_pin_changed'):
                node.change_pin({'migration_manifest':str(p)},'a'*64,'d'*64)

    def test_install_rejects_changed_binary_before_stopping_service(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            folder = root/'.lb-release-task'
            folder.mkdir()
            (folder/'metadata.json').write_text(json.dumps({'old':{'binary_sha256':'a'*64},'binary_sha256':'b'*64}))
            with patch('node.artifact_folder', return_value=folder), patch('node.digest', return_value='c'*64), patch('node.run') as run:
                with self.assertRaisesRegex(RuntimeError,'binary_changed_after_preflight'):
                    node.install({'binary_path':str(root/'sub2api')},'task')
                run.assert_not_called()

    def test_recovery_rejects_incompatible_schema_before_stopping_service(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            folder = root/'.lb-release-task';folder.mkdir()
            (folder/'metadata.json').write_text(json.dumps({'old':{'binary_sha256':'a'*64},'binary_sha256':'b'*64}))
            with patch('node.artifact_folder', return_value=folder), patch('node.digest', return_value='a'*64), patch('node.environment',return_value={}), patch('node.run') as run:
                run.return_value.returncode = 1
                with self.assertRaisesRegex(RuntimeError,'schema_not_compatible_with_recovery'):
                    node.recover({'binary_path':str(root/'sub2api')},'task')
                self.assertEqual(run.call_count,1)
                self.assertEqual(run.call_args.args[0][1],'-check-migrations')



if __name__ == '__main__':
    unittest.main()
