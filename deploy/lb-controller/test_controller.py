import json
from pathlib import Path
import subprocess
import tempfile
import threading
import time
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

    def test_upgrade_previews_and_applies_pending_schema_before_staging(self):
        task = self.submit(kind='upgrade', node_ids=['b'], version='2.3.4')
        task['target_commit'] = 'c'*40
        self.cfg['worker_transport'] = 'bundled'
        self.c.bundle = {'commit': 'c'*40}
        events = []
        def remote(node_id, action, args=None):
            events.append((node_id, action))
            if action == 'schema_preview':
                return {'fingerprint': 'f'*64, 'commit': 'c'*40, 'database': 'd'*64,
                        'pending': ['420_usage_discount.sql']}
            if action == 'schema_apply':
                return {'pending': []}
            return {}
        self.c.remote = remote
        self.c.prepare_upgrade_schema(task)
        self.assertEqual(events[:3], [('a', 'schema_preview'), ('b', 'schema_preview'), ('c', 'schema_preview')])
        self.assertEqual(events[3], ('a', 'schema_apply'))
        self.assertEqual(events[4:], [('a', 'schema_verify'), ('b', 'schema_verify'), ('c', 'schema_verify')])
        self.assertEqual(task['schema_plan']['pending'], [])
        self.assertEqual(task['schema_plan']['applied'], ['420_usage_discount.sql'])

    def test_upgrade_stops_on_divergent_schema_preview_without_applying(self):
        task = self.submit(kind='upgrade', node_ids=['b'], version='2.3.4')
        task['target_commit'] = 'c'*40
        self.cfg['worker_transport'] = 'bundled'
        self.c.bundle = {'commit': 'c'*40}
        events = []
        def remote(node_id, action, args=None):
            events.append((node_id, action))
            return {'fingerprint': 'f'*64 if node_id != 'c' else 'e'*64,
                    'commit': 'c'*40, 'database': 'd'*64, 'pending': ['420.sql']}
        self.c.remote = remote
        with self.assertRaisesRegex(RuntimeError, 'nodes_do_not_share_schema'):
            self.c.prepare_upgrade_schema(task)
        self.assertFalse(any(action == 'schema_apply' for _, action in events))

    def test_upgrade_schema_preview_must_match_locked_target_commit(self):
        task = self.submit(kind='upgrade', node_ids=['b'], version='2.3.4')
        task['target_commit'] = 'b'*40
        self.cfg['worker_transport'] = 'bundled'
        self.c.bundle = {'commit': 'c'*40}
        self.c.remote = lambda *args: {'fingerprint':'f'*64, 'commit':'c'*40,
                                       'database':'d'*64, 'pending':['420.sql']}
        with self.assertRaisesRegex(RuntimeError, 'schema_preview_changed'):
            self.c.prepare_upgrade_schema(task)

    def test_drain_timeout_force_decision_installs_only_after_explicit_choice(self):
        task = self.submit(kind='upgrade', node_ids=['b'], version='2.3.4', drain_timeout_seconds=10)
        self.c.refresh = lambda: None
        events = []
        state = {n: {'ready': True, 'health': True, 'traffic_control': True, 'maintenance': False,
                     'active_requests': 5 if n == 'b' else 0, 'version': '2.3.3', 'commit': 'a'*40,
                     'database': {'ok': True}, 'redis': {'ok': True}} for n in ('a','b','c')}
        clock = {'value': 0, 'timed_out': False}
        def remote(node_id, action, args=None):
            events.append((node_id, action, args or {}))
            if action == 'snapshot':
                if node_id == 'b' and state[node_id]['maintenance'] and not clock['timed_out']:
                    clock['value'] = 10
                    clock['timed_out'] = True
                if node_id == 'b' and task['state'] == 'drain_timeout_waiting' and not task.get('drain_decision'):
                    self.c.decide_drain(task['id'], {'decision': 'force'})
                return dict(state[node_id])
            if action == 'drain': state[node_id].update(maintenance=True, ready=False)
            if action == 'install': state[node_id].update(version='2.3.4', commit='b'*40, active_requests=0)
            if action == 'resume': state[node_id].update(maintenance=False, ready=True)
            return {}
        self.c.remote = remote
        def catalog(version):
            return {'version': version, 'commit': 'b'*40 if version == '2.3.4' else 'a'*40,
                    'assets': {'amd64': {}}}
        with patch('controller.release', side_effect=catalog), patch('controller.time.monotonic', side_effect=lambda: clock['value']), patch('controller.time.sleep'):
            self.c.perform(task)
        install = next(item for item in events if item[1] == 'install')
        self.assertTrue(install[2]['force'])
        self.assertEqual(task['state'], 'complete')

    def test_drain_timeout_abort_restores_traffic_without_install(self):
        task = self.submit(kind='upgrade', node_ids=['b'], version='2.3.4', drain_timeout_seconds=10)
        self.c.refresh = lambda: None
        events = []
        state = {n: {'ready': True, 'health': True, 'traffic_control': True, 'maintenance': False,
                     'active_requests': 3 if n == 'b' else 0, 'version': '2.3.3', 'commit': 'a'*40,
                     'database': {'ok': True}, 'redis': {'ok': True}} for n in ('a','b','c')}
        clock = {'value': 0, 'timed_out': False}
        def remote(node_id, action, args=None):
            events.append((node_id, action))
            if action == 'snapshot':
                if node_id == 'b' and state[node_id]['maintenance'] and not clock['timed_out']:
                    clock['value'] = 10
                    clock['timed_out'] = True
                if node_id == 'b' and task['state'] == 'drain_timeout_waiting' and not task['cancel_requested']:
                    self.c.decide_drain(task['id'], {'decision': 'abort'})
                return dict(state[node_id])
            if action == 'drain': state[node_id].update(maintenance=True, ready=False)
            if action == 'resume': state[node_id].update(maintenance=False, ready=True)
            return {}
        self.c.remote = remote
        def catalog(version):
            return {'version': version, 'commit': 'b'*40 if version == '2.3.4' else 'a'*40,
                    'assets': {'amd64': {}}}
        with patch('controller.release', side_effect=catalog), patch('controller.time.monotonic', side_effect=lambda: clock['value']), patch('controller.time.sleep'):
            self.c.perform(task)
        self.assertEqual(task['state'], 'cancelled', task)
        self.assertNotIn(('b', 'install'), events)
        self.assertTrue(state['b']['ready'])

    def test_drain_decision_requires_expired_upgrade_task_and_valid_timeout(self):
        task = self.submit(kind='upgrade', node_ids=['b'], version='2.3.4')
        with self.assertRaisesRegex(ValueError, 'invalid_drain_timeout'):
            self.submit(kind='upgrade', node_ids=['b'], version='2.3.4', drain_timeout_seconds=True)
        with self.assertRaisesRegex(ValueError, 'drain_decision_not_available'):
            self.c.decide_drain(task['id'], {'decision': 'continue'})
        task['state'] = 'drain_timeout_waiting'
        self.c.save(task)
        self.assertEqual(self.c.decide_drain(task['id'], {'decision': 'force'})['drain_decision'], 'force')
        self.assertEqual(self.c.consume_drain_decision(task['id']), 'force')
        with self.assertRaisesRegex(ValueError, 'drain_decision_not_available'):
            self.c.decide_drain(task['id'], {'decision': 'continue'})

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

    def test_force_upgrade_bypasses_readiness_and_active_request_wait(self):
        self.cfg['readiness_lb_confirmed'] = False
        task = self.submit(kind='force_upgrade', node_ids=['b'], version='2.3.4')
        self.c.refresh = lambda: None
        events = []
        state = {n: {'ready': True, 'health': True, 'traffic_control': True, 'maintenance': False, 'active_requests': 0, 'version': '2.3.3', 'commit': 'a'*40, 'database': {'ok': True}, 'redis': {'ok': True}} for n in ('a', 'b', 'c')}
        state['a']['ready'] = False
        state['c']['ready'] = False
        state['b']['active_requests'] = 5
        def remote(n, action, args=None):
            events.append((n, action, args or {}))
            if action == 'snapshot': return state[n]
            if action == 'drain': state[n].update(maintenance=True, ready=False)
            if action == 'install': state[n].update(version='2.3.4', commit='b'*40, active_requests=0)
            if action == 'resume': state[n].update(maintenance=False, ready=True)
            return {}
        self.c.remote = remote
        def catalog(v): return {'version': v, 'commit': 'b'*40 if v == '2.3.4' else 'a'*40, 'assets': {'amd64': {'url': 'fixture', 'sha256': 'c'*64}}}
        with patch('controller.release', side_effect=catalog): self.c.perform(task)
        self.assertEqual(task['state'], 'complete')
        install = next(item for item in events if item[1] == 'install')
        self.assertTrue(install[2]['force'])
        self.assertLess(next(i for i, item in enumerate(events) if item[1] == 'drain'), next(i for i, item in enumerate(events) if item[1] == 'install'))
        self.assertTrue(state['b']['ready'])

    def test_foreign_nodes_and_arbitrary_task_arguments_are_rejected(self):
        with self.assertRaisesRegex(ValueError, 'invalid_target_nodes'): self.submit(node_ids=['foreign'])
        with self.assertRaisesRegex(ValueError, 'unexpected_task_fields'): self.submit(command='reboot')

    def test_unknown_resume_blocks_mutations_until_successful_reconciliation(self):
        task = self.submit(kind='resume', node_ids=['b', 'c'])
        self.c.refresh = lambda: None
        events = []
        def remote(n, action, args=None):
            events.append((n, action))
            self.c.cancel(task['id'])
            raise RuntimeError('node_command_result_unknown')
        self.c.remote = remote
        self.c.perform(task)
        saved = self.c.tasks()[0]
        self.assertEqual(saved['state'], 'failed')
        self.assertEqual(saved['recovery'], 'manual_recovery_required')
        self.assertEqual(saved['pending_mutation'], {'node_id': 'b', 'action': 'resume'})
        self.assertTrue(saved['cancel_requested'])
        self.assertEqual(events, [('b', 'resume')])
        # An idempotent receipt is still readable while new mutations are blocked.
        self.assertEqual(self.submit(id=task['id'], kind='resume', node_ids=['b', 'c'])['id'], task['id'])
        with self.assertRaisesRegex(ValueError, 'requires_reconciliation'):
            self.submit()
        for info in ({'health': True, 'ready': True, 'maintenance': False},
                     {'health': True, 'ready': True, 'maintenance': False, 'mutation_in_progress': True}):
            self.c.remote = lambda *args: info
            with self.assertRaisesRegex(ValueError, 'manual_recovery'):
                self.c.reconcile(task['id'])
            with self.assertRaisesRegex(ValueError, 'requires_reconciliation'):
                self.submit()
        self.c.remote = lambda *args: {'health': True, 'ready': True, 'maintenance': False, 'mutation_in_progress': False}
        self.c.reconcile(task['id'])
        self.assertTrue(self.submit()['id'])

    def test_standalone_resume_ssh_timeout_persists_manual_reconciliation_gate(self):
        task = self.submit(kind='resume')
        self.c.nodes['b']['ssh'] = 'fixture-only'
        self.c.refresh = lambda: None
        with patch('controller.subprocess.run', side_effect=subprocess.TimeoutExpired('ssh', 35)) as ssh:
            self.c.perform(task)
        self.assertEqual(ssh.call_count, 1)
        saved = self.c.tasks()[0]
        self.assertEqual(saved['error'], 'node_command_result_unknown')
        self.assertEqual(saved['recovery'], 'manual_recovery_required')
        self.assertEqual(saved['pending_mutation']['action'], 'resume')
        with self.assertRaisesRegex(ValueError, 'requires_reconciliation'):
            self.submit()

    def test_real_worker_unconfirmed_resume_blocks_without_automatic_remutation(self):
        task = self.submit(kind='resume', node_ids=['b', 'c'])
        self.c.nodes['b'].update(ssh='fixture-only', data_dir=self.tmp.name, service='fixture.service')
        marker = Path(self.tmp.name)/'lb-maintenance'
        marker.write_text('maintenance\n')
        self.c.refresh = lambda: None
        def ssh(argv, **kwargs):
            try:
                node.maintenance(self.c.nodes['b'], False)
            except RuntimeError as exc:
                # The worker's real error travels through the SSH JSON protocol
                # and Controller.remote, rather than mocking the error at mutate.
                return subprocess.CompletedProcess(argv, 0, json.dumps({'ok': False, 'error': str(exc)}), '')
            self.fail('fixture should leave resume unconfirmed')
        with patch('controller.subprocess.run', side_effect=ssh) as transport, patch('node.run') as signal, \
             patch('node.probe', return_value={'traffic_control': True}), \
             patch('node.time.monotonic', side_effect=[0, 0, 11]):
            self.c.perform(task)
        self.assertFalse(marker.exists(), 'the marker mutation really happened')
        signal.assert_called_once()
        self.assertIn('--signal=SIGUSR2', signal.call_args.args[0])
        self.assertEqual(transport.call_count, 1, 'no retry, resume, recovery or cleanup mutation')
        saved = self.c.task(task['id'])
        self.assertEqual(saved['error'], 'traffic_state_unconfirmed')
        self.assertEqual(saved['recovery'], 'manual_recovery_required')
        self.assertEqual(saved['pending_mutation'], {'node_id': 'b', 'action': 'resume'})
        with self.assertRaisesRegex(ValueError, 'requires_reconciliation'):
            self.submit()

    def test_terminal_pending_cleanup_blocks_concurrent_submit_and_live_reconcile(self):
        task = self.submit(kind='upgrade', version='2.3.4')
        task['state'] = 'complete'  # Also cover legacy terminal cleanup receipts.
        self.c.save(task)
        entered, finish = threading.Event(), threading.Event()
        errors = []
        def remote(*args):
            entered.set()
            if not finish.wait(5):
                raise RuntimeError('fixture_cleanup_timeout')
            return {}
        self.c.remote = remote
        def cleanup():
            try:
                self.c.mutate(task, 'b', 'cleanup', {'task_id': task['id']})
            except Exception as exc:
                errors.append(exc)
        thread = threading.Thread(target=cleanup)
        thread.start()
        try:
            self.assertTrue(entered.wait(5))
            with self.assertRaisesRegex(ValueError, 'requires_reconciliation'):
                self.submit()
            self.c.remote = lambda *args: {'health': True, 'ready': True, 'maintenance': False, 'mutation_in_progress': True}
            with self.assertRaisesRegex(ValueError, 'manual_recovery'):
                self.c.reconcile(task['id'])
        finally:
            finish.set()
            thread.join(5)
        self.assertFalse(thread.is_alive())
        self.assertFalse(errors)
        self.assertNotIn('pending_mutation', self.c.task(task['id']))
        self.assertTrue(self.submit()['id'])

    def test_terminal_pending_cleanup_survives_restart_and_history_retention(self):
        task = self.submit(kind='upgrade', version='2.3.4')
        task.update(state='complete', pending_mutation={'node_id': 'b', 'action': 'cleanup'}, reconciled_at=1)
        self.c.save(task)
        # UI history stays bounded, but safety admission/startup and ID lookups
        # must not lose an older outstanding intent behind 100 terminal receipts.
        for _ in range(100):
            receipt = {**task, 'id': str(uuid.uuid4()), 'state': 'complete'}
            receipt.pop('pending_mutation')
            self.c.db.execute('INSERT INTO tasks VALUES(?,?,?)', (receipt['id'], 'fixture', json.dumps(receipt)))
        self.c.db.commit()
        self.assertNotIn(task['id'], [t['id'] for t in self.c.tasks()])
        with self.assertRaisesRegex(ValueError, 'requires_reconciliation'):
            self.submit()
        self.c.db.close()
        self._cleanups.pop()
        self.c = Controller(self.cfg, Path(self.tmp.name))
        self.addCleanup(self.c.db.close)
        saved = self.c.task(task['id'])
        self.assertEqual(saved['state'], 'interrupted')
        self.assertEqual(saved['pending_mutation']['action'], 'cleanup')
        with self.assertRaisesRegex(ValueError, 'requires_reconciliation'):
            self.submit()
        self.assertEqual(self.submit(id=task['id'], kind='upgrade', version='2.3.4')['id'], task['id'])
        self.c.remote = lambda *args: {'health': True, 'ready': True, 'maintenance': False, 'mutation_in_progress': False}
        self.c.reconcile(task['id'])
        self.assertNotIn('pending_mutation', self.c.task(task['id']))
        self.assertTrue(self.submit()['id'])

    def upgrade_fixture(self):
        task = self.submit(kind='upgrade', node_ids=['b', 'c'], version='2.3.4')
        self.c.refresh = lambda: None
        events = []
        state = {n: {'ready': True, 'health': True, 'traffic_control': True, 'maintenance': False, 'active_requests': 0,
                     'version': '2.3.3', 'commit': 'a'*40, 'database': {'ok': True}, 'redis': {'ok': True}} for n in ('a', 'b', 'c')}
        def remote(n, action, args=None):
            events.append((n, action))
            if action == 'snapshot': return dict(state[n])
            if action == 'drain': state[n].update(maintenance=True, ready=False)
            if action == 'install': state[n].update(version='2.3.4', commit='b'*40)
            if action == 'resume': state[n].update(maintenance=False, ready=True)
            return {}
        def catalog(v):
            return {'version': v, 'commit': 'b'*40 if v == '2.3.4' else 'a'*40, 'assets': {'amd64': {}}}
        return task, events, state, remote, catalog

    def test_upgrade_cleanup_stays_nonterminal_between_pending_intents(self):
        task, events, state, remote, catalog = self.upgrade_fixture()
        self.c.remote = remote
        save = self.c.save
        gaps = []
        def observe_save(current):
            save(current)
            if current['state'] == 'cleaning' and not current.get('pending_mutation'):
                gaps.append(current['id'])
                with self.assertRaisesRegex(ValueError, 'site_task_already_running'):
                    self.submit()
                with self.assertRaisesRegex(ValueError, 'only_interrupted_tasks'):
                    self.c.reconcile(current['id'])
        self.c.save = observe_save
        with patch('controller.release', side_effect=catalog):
            self.c.perform(task)
        self.assertTrue(gaps)
        self.assertEqual(task['state'], 'complete')
        self.assertTrue(self.submit()['id'])

    def test_unknown_upgrade_phases_preserve_artifacts_and_stop_mutations(self):
        for phase in ('stage', 'drain', 'install', 'resume', 'recover', 'cleanup'):
            with self.subTest(phase=phase):
                # Each subcase has its own SQLite history and reconciliation gate.
                with tempfile.TemporaryDirectory() as tmp:
                    original = self.c
                    self.c = Controller(self.cfg, Path(tmp))
                    try:
                        task, events, state, base, catalog = self.upgrade_fixture()
                        def remote(n, action, args=None):
                            if n == 'b' and action == phase:
                                events.append((n, action))
                                raise RuntimeError('node_command_result_unknown')
                            if phase == 'recover' and n == 'b' and action == 'install':
                                events.append((n, action))
                                raise RuntimeError('upgrade_startup_unhealthy')
                            return base(n, action, args)
                        self.c.remote = remote
                        with patch('controller.release', side_effect=catalog):
                            self.c.perform(task)
                        self.assertEqual(task['recovery'], 'manual_recovery_required')
                        self.assertEqual(task['pending_mutation']['action'], phase)
                        unknown = events.index(('b', phase))
                        self.assertFalse(any(action != 'snapshot' for _, action in events[unknown+1:]), events)
                        with self.assertRaisesRegex(ValueError, 'requires_reconciliation'):
                            self.submit()
                    finally:
                        self.c.db.close()
                        self.c = original

    def test_resumed_snapshot_failure_requires_recovery_drain_and_stops_next_node(self):
        task, events, state, base, catalog = self.upgrade_fixture()
        def remote(n, action, args=None):
            if n == 'b' and action == 'snapshot' and ('b', 'resume') in events:
                events.append((n, action))
                state[n]['active_requests'] = 1  # A new SSE entered after resume.
                raise RuntimeError('node_transport_failed')
            if action == 'recover':
                events.append((n, action))
                raise RuntimeError('recovery_drain_timeout_no_force_kill')
            return base(n, action, args)
        self.c.remote = remote
        with patch('controller.release', side_effect=catalog):
            self.c.perform(task)
        self.assertEqual(task['recovery'], 'manual_recovery_required')
        self.assertIn(('b', 'recover'), events)
        self.assertNotIn(('c', 'drain'), events)
        self.assertFalse(any(action == 'cleanup' for _, action in events))
        self.assertEqual(events.count(('b', 'resume')), 1)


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

    def test_force_install_allows_active_requests_after_maintenance(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            folder = root/'.lb-release-task'; folder.mkdir()
            target, staged = root/'sub2api', folder/'sub2api'
            target.write_bytes(b'old'); staged.write_bytes(b'new')
            (folder/'metadata.json').write_text(json.dumps({'old':{'binary_sha256':'a'*64},'binary_sha256':'b'*64,'release':{'version':'2.3.4','commit':'b'*40}}))
            (folder/'config-guard').write_text('guard')
            def artifact_digest(path):
                if str(path) == str(target): return 'a'*64
                if str(path) == str(staged) or str(path) == '/proc/123/exe': return 'b'*64
                raise AssertionError(f'unexpected digest path: {path}')
            node_cfg = {'binary_path':str(target), 'service':'sub2api.service'}
            with patch('node.artifact_folder', return_value=folder), patch('node.digest', side_effect=artifact_digest), patch('node.probe', return_value={'health':True,'traffic_control':True,'maintenance':True,'active_requests':5}), patch('node.unit', side_effect=[{'MainPID':'0'},{'MainPID':'123'}]), patch('node.environment', return_value={}), patch('node.configuration_guard', return_value='guard'), patch('node.run') as run, patch('node.change_pin'), patch('node.os.replace'), patch('node.os.chown'), patch('node.os.chmod'):
                run.return_value.returncode = 0
                with self.assertRaisesRegex(RuntimeError, 'node_not_drained'):
                    node.install(node_cfg, 'task', force=False)
                self.assertFalse(any(call.args[0][:2] == ['systemctl', 'stop'] for call in run.call_args_list))
                result = node.install(node_cfg, 'task', force=True)
            self.assertEqual(result['version'], '2.3.4')
            self.assertTrue(any(call.args[0][:2] == ['systemctl', 'stop'] for call in run.call_args_list))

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
