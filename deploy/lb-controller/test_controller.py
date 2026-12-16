import json
from pathlib import Path
import subprocess
import tempfile
import threading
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
        self.cfg['worker_transport'] = 'bundled'
        self.cfg['migration_write_enabled'] = True
        self.c.bundle = {'commit': 'c'*40}
        preview = self.submit(kind='schema_preview', node_ids=['a','b','c'], version='2.3.4')
        plan = {'fingerprint': 'f'*64, 'commit': 'b'*40, 'database': 'd'*64,
                'pending': ['420_usage_discount.sql', '421_oauth_apps.sql']}
        preview.update(state='complete', schema_plan=plan)
        self.c.save(preview)
        task, events, _, base, catalog = self.upgrade_fixture(
            node_ids=['a', 'b', 'c'], apply_migrations=True, preview_id=preview['id'])
        task['preview_id'] = preview['id']
        applied = {'value': False}
        def remote(n, action, args=None):
            if action.startswith('schema_'):
                events.append((n, action))
                if action == 'schema_preview':
                    return {**plan, 'pending': [] if applied['value'] else plan['pending'], 'replica': False}
                if action == 'schema_apply':
                    self.assertEqual(args['fingerprint'], plan['fingerprint'])
                    applied['value'] = True
                    return {**plan, 'pending': [], 'applied': plan['pending']}
                return dict(plan, pending=[], replica=False)
            return base(n, action, args)
        self.c.remote = remote
        with patch('controller.release', side_effect=catalog):
            self.c.perform(task)
        self.assertEqual(task['state'], 'complete', task)
        writes = [(n, a) for n, a in events if a != 'snapshot']
        self.assertEqual(writes[:10], [('a', 'schema_preview'), ('b', 'schema_preview'), ('c', 'schema_preview'),
                                      ('a', 'schema_apply'), ('a', 'schema_preview'), ('a', 'schema_verify'),
                                      ('b', 'schema_preview'), ('b', 'schema_verify'), ('c', 'schema_preview'),
                                      ('c', 'schema_verify')])
        self.assertEqual(task['schema_plan']['pending'], [])
        self.assertEqual(task['schema_plan']['applied'], plan['pending'])

    def auto_upgrade_fixture(self, pending, kind='upgrade', write_enabled=True, current=(),
                             saved_pending=None, node_ids=None, fail_verify=False, **options):
        self.cfg.update(worker_transport='bundled', migration_write_enabled=write_enabled)
        self.c.bundle = {'commit': 'c'*40}
        plan = {'fingerprint': 'f'*64, 'commit': 'b'*40, 'database': 'd'*64, 'pending': pending}
        if saved_pending is not None:
            preview = self.submit(kind='schema_preview', node_ids=['a','b','c'], version='2.3.4')
            preview.update(state='complete', schema_plan={**plan, 'pending': saved_pending})
            self.c.save(preview)
            options['preview_id'] = preview['id']
        task, events, nodes, base, catalog = self.upgrade_fixture(kind=kind, node_ids=node_ids or ['a','b','c'], **options)
        for n in current:
            nodes[n].update(version='2.3.4', commit='b'*40)
        applied = {'value': False}
        def remote(n, action, args=None):
            if action.startswith('schema_'):
                events.append((n, action))
                if action == 'schema_preview':
                    return {**plan, 'pending': [] if applied['value'] else plan['pending'], 'replica': False}
                if action == 'schema_apply':
                    self.assertEqual(args['fingerprint'], plan['fingerprint'])
                    applied['value'] = True
                    return {**plan, 'pending': [], 'applied': plan['pending']}
                if fail_verify and action == 'schema_verify':
                    raise RuntimeError('guard_not_ready')
                return dict(plan, pending=[], replica=False)
            return base(n, action, args)
        self.c.remote = remote
        with patch('controller.release', side_effect=catalog):
            self.c.perform(task)
        return task, events

    def test_upgrade_auto_applies_pending_migrations_without_preview_task(self):
        task, events = self.auto_upgrade_fixture(['422.sql', '423.sql'])
        self.assertEqual(task['state'], 'complete', task)
        self.assertTrue(task['auto_apply_migrations'])
        self.assertNotIn('preview_id', task)
        writes = [(n, a) for n, a in events if a != 'snapshot']
        self.assertLess(writes.index(('a', 'schema_apply')), writes.index(('b', 'stage')))
        self.assertEqual(task['schema_plan']['pending'], [])
        self.assertEqual(task['schema_plan']['applied'], ['422.sql', '423.sql'])

    def test_force_upgrade_auto_applies_pending_migrations_without_preview_task(self):
        task, events = self.auto_upgrade_fixture(['422.sql'], kind='force_upgrade')
        self.assertEqual(task['state'], 'complete', task)
        self.assertIn(('a', 'schema_apply'), events)

    def test_upgrade_auto_preview_without_pending_skips_schema_write(self):
        task, events = self.auto_upgrade_fixture([])
        self.assertEqual(task['state'], 'complete', task)
        self.assertTrue(task['auto_apply_migrations'])
        self.assertFalse(any(action == 'schema_apply' for _, action in events))

    def test_upgrade_without_write_flag_still_requires_explicit_preview(self):
        task, events = self.auto_upgrade_fixture(['422.sql'], write_enabled=False)
        self.assertEqual(task['state'], 'failed')
        self.assertEqual(task['error'], 'schema_preview_required')
        self.assertFalse(any(action in ('schema_apply', 'stage') for _, action in events))

    def test_explicit_false_never_becomes_standing_authorization(self):
        task, events = self.auto_upgrade_fixture(['422.sql'], apply_migrations=False)
        self.assertEqual(task['error'], 'pending_release_migrations')
        self.assertFalse(task['apply_migrations'])
        self.assertTrue(all(action == 'schema_preview' for _, action in events))

    def test_aligned_nodes_only_finish_schema_work(self):
        for pending in ([], ['422.sql']):
            with self.subTest(pending=pending):
                task, events = self.auto_upgrade_fixture(pending, current=['a','b','c'])
                self.assertEqual(task['state'], 'complete', task)
                self.assertTrue(all(action == 'snapshot' or action.startswith('schema_') for _, action in events))
                self.assertEqual([n for n, action in events if action == 'schema_verify'], ['a','b','c'] if pending else [])

    def test_partial_alignment_installs_only_outdated_nodes(self):
        task, events = self.auto_upgrade_fixture([], current=['a','c'])
        self.assertEqual(task['state'], 'complete', task)
        self.assertEqual([n for n, action in events if action == 'install'], ['b'])

    def test_clean_read_only_preview_allows_subset_without_write_permission(self):
        for kind in ('upgrade', 'force_upgrade'):
            with self.subTest(kind=kind):
                task, events = self.auto_upgrade_fixture([], kind=kind, write_enabled=False, saved_pending=[],
                                                         node_ids=['b'], apply_migrations=False)
                self.assertEqual(task['state'], 'complete', task)
                self.assertEqual([n for n, action in events if action == 'schema_preview'], ['a','b','c'])
                self.assertNotIn(('a', 'schema_apply'), events)
                self.assertIn(('b', 'install'), events)

    def test_stale_clean_preview_fails_before_staging(self):
        task, events = self.auto_upgrade_fixture(['422.sql'], write_enabled=False, saved_pending=[])
        self.assertEqual(task['error'], 'schema_preview_changed')
        self.assertFalse(any(action in ('schema_apply', 'stage', 'drain') for _, action in events))

    def test_auto_pending_subset_never_applies(self):
        task, events = self.auto_upgrade_fixture(['422.sql'], node_ids=['b'])
        self.assertEqual(task['error'], 'all_enrolled_nodes_required')
        self.assertFalse(any(action in ('schema_apply', 'stage') for _, action in events))

    def test_failed_verification_after_write_blocks_next_mutation(self):
        task, events = self.auto_upgrade_fixture(['422.sql'], fail_verify=True)
        self.assertIn(('a', 'schema_apply'), events)
        self.assertEqual(task['recovery'], 'manual_recovery_required')
        with self.assertRaisesRegex(ValueError, 'interrupted_task_requires_reconciliation'):
            self.submit()

    def test_pending_schema_plan_is_revalidated_before_first_drain(self):
        self.cfg['worker_transport'] = 'bundled'
        self.cfg['migration_write_enabled'] = True
        self.c.bundle = {'commit': 'c'*40}
        preview = self.submit(kind='schema_preview', node_ids=['a','b','c'], version='2.3.4')
        plan = {'fingerprint':'f'*64, 'commit':'c'*40, 'database':'d'*64, 'pending':['420.sql']}
        preview.update(state='complete', schema_plan=plan)
        self.c.save(preview)
        task, events, _, base, catalog = self.upgrade_fixture(
            node_ids=['a', 'b', 'c'], apply_migrations=True, preview_id=preview['id'])
        pending = {'value':True}
        def remote(n, action, args=None):
            if action == 'schema_preview':
                return {**plan, 'fingerprint':'e'*64 if not pending['value'] else plan['fingerprint'],
                        'pending':plan['pending'] if pending['value'] else []}
            if action == 'stage':
                pending['value'] = False
                return {}
            return base(n, action, args)
        self.c.remote = remote
        with patch('controller.release', side_effect=catalog): self.c.perform(task)
        self.assertEqual(task['error'], 'schema_preview_changed')
        self.assertFalse(any(action == 'drain' for _, action in events))
        self.assertFalse(any(action == 'install' for _, action in events))

    def test_manual_preview_apply_is_also_bound_to_completed_plan(self):
        self.cfg.update(worker_transport='bundled', migration_write_enabled=True)
        self.c.bundle = {'commit':'c'*40}
        preview = self.submit(kind='schema_preview', node_ids=['a','b','c'], version='2.3.4')
        preview.update(state='complete', schema_plan={'fingerprint':'f'*64,'commit':'c'*40,'database':'d'*64,'pending':['420.sql']})
        self.c.save(preview)
        task = self.submit(kind='schema_apply', node_ids=['a','b','c'], version='2.3.4', preview_id=preview['id'], apply_migrations=True)
        self.c.remote = lambda n, action, args=None: ({'fingerprint':'e'*64,'commit':'c'*40,'database':'d'*64,'pending':['420.sql']} if action=='schema_preview' else {'commit':'c'*40,'database':'d'*64,'pending':[]})
        self.c.perform(task)
        self.assertEqual(task['error'], 'schema_preview_changed')
        self.assertFalse(any(step['phase']=='applying_schema' for step in task['steps']))

    def test_manual_migration_apply_accepts_pending_preview_when_confirmed(self):
        self.cfg.update(worker_transport='bundled', migration_write_enabled=True)
        self.c.bundle = {'commit':'c'*40}
        plan = {'fingerprint':'f'*64, 'commit':'c'*40, 'database':'d'*64, 'pending':['420.sql']}
        preview = self.submit(kind='schema_preview', node_ids=['a','b','c'], version='2.3.4')
        preview.update(state='complete', schema_plan=plan)
        self.c.save(preview)
        task = self.submit(kind='schema_apply', node_ids=['a','b','c'], version='2.3.4',
                           preview_id=preview['id'], apply_migrations=True)
        self.c.remote = lambda n, action, args=None: (
            {**plan, 'replica':False} if action == 'schema_preview' else
            {**plan, 'pending':[], 'applied':plan['pending']} if action == 'schema_apply' else
            {**plan, 'pending':[], 'replica':False})
        self.c.perform(task)
        self.assertEqual(task['state'], 'complete', task)
        self.assertEqual(task['schema_plan']['applied'], plan['pending'])

    def test_old_upgrade_client_never_authorizes_schema_writes(self):
        self.cfg['worker_transport'] = 'bundled'
        self.cfg['migration_write_enabled'] = True
        self.c.bundle = {'commit': 'c'*40}
        preview = self.submit(kind='schema_preview', node_ids=['a','b','c'], version='2.3.4')
        preview.update(state='complete', schema_plan={'fingerprint':'f'*64, 'commit':'b'*40,
                      'database':'d'*64, 'pending':['new.sql']})
        self.c.save(preview)
        task, events, _, base, catalog = self.upgrade_fixture(kind='force_upgrade', preview_id=preview['id'])
        def remote(n, action, args=None):
            if action == 'schema_preview':
                return {'fingerprint': 'f'*64, 'commit': 'b'*40, 'database': 'd'*64, 'pending': ['new.sql']}
            return base(n, action, args)
        self.c.remote = remote
        with patch('controller.release', side_effect=catalog):
            self.c.perform(task)
        self.assertEqual(task['error'], 'pending_release_migrations')
        self.assertFalse(any(action == 'schema_apply' for _, action in events))

    def test_upgrade_requires_explicit_opt_in_and_all_node_preview(self):
        self.cfg['worker_transport'] = 'bundled'
        self.c.bundle = {'commit': 'c'*40}
        self.cfg['migration_write_enabled'] = True
        preview = self.submit(kind='schema_preview', node_ids=['a','b','c'], version='2.3.4')
        preview.update(state='complete', schema_plan={'fingerprint':'f'*64, 'commit':'c'*40,
                      'database':'d'*64, 'pending':['420.sql']})
        self.c.save(preview)
        upgrade = self.submit(kind='upgrade', node_ids=['a','b','c'], version='2.3.4', apply_migrations=True,
                              preview_id=preview['id'])
        self.assertEqual(upgrade['preview_id'], preview['id'])
        with self.assertRaisesRegex(ValueError, 'all_enrolled_nodes_required'):
            self.submit(kind='upgrade', node_ids=['b'], version='2.3.4', apply_migrations=True,
                        preview_id=preview['id'], id=str(uuid.uuid4()))

    def test_migration_write_requires_root_enrollment_authorization(self):
        self.cfg.update(worker_transport='bundled', migration_write_enabled=False)
        self.c.bundle = {'commit':'c'*40}
        preview = self.submit(kind='schema_preview', node_ids=['a','b','c'], version='2.3.4')
        preview.update(state='complete', schema_plan={'fingerprint':'f'*64, 'commit':'c'*40,
                      'database':'d'*64, 'pending':['420.sql']})
        self.c.save(preview)
        with self.assertRaisesRegex(ValueError, 'schema_write_not_authorized'):
            self.submit(kind='schema_apply', node_ids=['a','b','c'], version='2.3.4',
                        apply_migrations=True, preview_id=preview['id'])

    def test_state_reports_root_migration_write_setting(self):
        self.cfg['migration_write_enabled'] = False
        state = self.c.state()
        self.assertFalse(state['migration_write_enabled'])
        self.assertTrue(state['supports_inline_migration_preview'])
        self.cfg['migration_write_enabled'] = True
        self.assertTrue(self.c.state()['migration_write_enabled'])

    def test_manual_migration_apply_requires_root_enrollment_authorization(self):
        self.cfg.update(worker_transport='bundled', migration_write_enabled=False)
        self.c.bundle = {'commit':'c'*40}
        preview = self.submit(kind='schema_preview', node_ids=['a','b','c'], version='2.3.4')
        preview.update(state='complete', schema_plan={'fingerprint':'f'*64, 'commit':'c'*40,
                      'database':'d'*64, 'pending':['420.sql']})
        self.c.save(preview)
        with self.assertRaisesRegex(ValueError, 'schema_write_not_authorized'):
            self.submit(kind='schema_apply', node_ids=['a','b','c'], version='2.3.4',
                        preview_id=preview['id'], apply_migrations=True)

    def test_manual_migration_apply_rechecks_root_authorization_before_writing(self):
        self.cfg.update(worker_transport='bundled', migration_write_enabled=True)
        self.c.bundle = {'commit':'c'*40}
        preview = self.submit(kind='schema_preview', node_ids=['a','b','c'], version='2.3.4')
        plan = {'fingerprint':'f'*64, 'commit':'c'*40, 'database':'d'*64, 'pending':['420.sql']}
        preview.update(state='complete', schema_plan=plan)
        self.c.save(preview)
        task = self.submit(kind='schema_apply', node_ids=['a','b','c'], version='2.3.4',
                           preview_id=preview['id'], apply_migrations=True)
        self.cfg['migration_write_enabled'] = False
        events = []
        self.c.remote = lambda n, action, args=None: (events.append((n, action)) or plan)
        self.c.perform(task)
        self.assertEqual(task['error'], 'schema_write_not_authorized')
        self.assertFalse(any(action == 'schema_apply' for _, action in events))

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
            self.c.prepare_schema(task)
        self.assertFalse(any(action == 'schema_apply' for _, action in events))

    def test_upgrade_schema_preview_must_match_locked_target_commit(self):
        task = self.submit(kind='upgrade', node_ids=['b'], version='2.3.4')
        task['target_commit'] = 'b'*40
        self.cfg['worker_transport'] = 'bundled'
        self.c.bundle = {'commit': 'c'*40}
        self.c.remote = lambda *args: {'fingerprint':'f'*64, 'commit':'c'*40,
                                       'database':'d'*64, 'pending':['420.sql']}
        with self.assertRaisesRegex(RuntimeError, 'schema_preview_changed'):
            self.c.prepare_schema(task)

    def run_drain_choice(self, choice, finish_during_choice=False, lose_capacity=False):
        task, events, state, base, catalog = self.upgrade_fixture(drain_timeout_seconds=10)
        state['b']['active_requests'] = 7
        installs = []
        clock = [0]
        def remote(n, action, args=None):
            if action == 'install':
                installs.append((n, args['force']))
            return base(n, action, args)
        def pause(seconds):
            clock[0] += seconds
            if clock[0] > 30:
                raise AssertionError('drain did not terminate')
            current = self.c.task(task['id'])
            if current['state'] == 'drain_timeout_waiting':
                self.assertEqual(current['drain_progress']['active_requests'], 7)
                self.assertFalse(installs)
                self.c.decide_drain(task['id'], {'node_id': 'b', 'round': 1, 'decision': choice})
                if finish_during_choice:
                    state['b']['active_requests'] = 0
                if lose_capacity:
                    state['a']['ready'] = state['c']['ready'] = False
            elif current['drain_progress']['round'] == 2:
                self.assertEqual(current['drain_progress']['remaining_seconds'], 10)
                state['b']['active_requests'] = 0
        self.c.remote = remote
        with patch('controller.release', side_effect=catalog), patch('controller.time.monotonic', return_value=0) as timer,                 patch('controller.time.sleep', side_effect=pause):
            timer.side_effect = lambda: clock[0]
            self.c.perform(task)
        self.assertNotIn('drain_decision', self.c.task(task['id']))
        self.assertNotIn('drain_progress', task)
        return task, installs, events

    def test_drain_timeout_force_only_affects_current_node(self):
        task, installs, _ = self.run_drain_choice('force')
        self.assertEqual(task['state'], 'complete', task)
        self.assertEqual(installs, [('b', True), ('c', False)])

    def test_natural_completion_discards_force(self):
        task, installs, _ = self.run_drain_choice('force', finish_during_choice=True)
        self.assertEqual(task['state'], 'complete', task)
        self.assertEqual(installs, [('b', False), ('c', False)])

    def test_drain_timeout_continue_then_drain_normally(self):
        task, installs, _ = self.run_drain_choice('continue')
        self.assertEqual(task['state'], 'complete', task)
        self.assertEqual(installs, [('b', False), ('c', False)])
        self.assertEqual(task['drain_results'][0]['round'], 2)

    def test_drain_timeout_abort_beats_natural_completion(self):
        task, installs, events = self.run_drain_choice('abort', finish_during_choice=True)
        self.assertEqual(task['state'], 'cancelled', task)
        self.assertEqual(installs, [])
        self.assertIn(('b', 'resume'), events)
        self.assertNotIn(('c', 'drain'), events)

    def test_force_choice_still_needs_spare_capacity(self):
        task, installs, events = self.run_drain_choice('force', lose_capacity=True)
        self.assertEqual(task['error'], 'no_other_ready_node')
        self.assertEqual(installs, [])
        self.assertIn(('b', 'resume'), events)

    def test_decisions_bound_to_node_round_and_upgrade_kind(self):
        for timeout in (True, 9, 3601, 90.5, '300'):
            with self.assertRaisesRegex(ValueError, 'invalid_drain_timeout'):
                self.submit(drain_timeout_seconds=timeout)
        task = self.submit()
        choice = {'decision': 'continue', 'node_id': 'b', 'round': 2}
        with self.assertRaisesRegex(ValueError, 'drain_decision_not_available'):
            self.c.decide_drain(task['id'], choice)
        task.update(state='drain_timeout_waiting', drain_progress={'node_id': 'b', 'round': 2})
        self.c.save(task)
        for stale in (dict(choice, node_id='c'), dict(choice, round=1)):
            with self.assertRaisesRegex(ValueError, 'drain_decision_not_available'):
                self.c.decide_drain(task['id'], stale)
        with self.assertRaisesRegex(ValueError, 'force_upgrade_decision_required'):
            self.c.decide_drain(task['id'], dict(choice, decision='force'))
        self.c.decide_drain(task['id'], choice)
        with self.assertRaisesRegex(ValueError, 'drain_decision_not_available'):
            self.c.decide_drain(task['id'], choice)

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

    def upgrade_fixture(self, kind='upgrade', node_ids=None, **options):
        if kind in ('upgrade','force_upgrade') and options.get('apply_migrations'):
            self.cfg.update(worker_transport='bundled', migration_write_enabled=True)
            self.c.bundle = {'commit':'b'*40}
        task = self.submit(kind=kind, node_ids=node_ids or ['b', 'c'], version='2.3.4', **options)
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
