"""Offline worker regressions; all service, process and network calls are mocked."""
import json
import os
from pathlib import Path
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import patch

import node


class EnvironmentTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name)
        self.spec = {'service': 'fixture.service', 'binary_path': '/opt/sub2api/sub2api',
                     'data_dir': '/opt/sub2api/data', 'config_path': '/opt/sub2api/data/config.yaml', 'env_files': []}
        self.env = {'DATA_DIR': self.spec['data_dir'], 'CONFIG_FILE': self.spec['config_path'], 'DATABASE_HOST': 'database-b'}
        self.manager_env = ''
        self.network_namespaces = {'/proc/self/ns/net': 101, '/proc/1/ns/net': 101, '/proc/42/ns/net': 101}
        self.props = dict.fromkeys(('ExecStartPre', 'ExecStartPost', 'ExecStop', 'ExecStopPost', 'ExecCondition',
                                  'PassEnvironment', 'UnsetEnvironment', 'PAMName', 'RootDirectory', 'RootImage',
                                  'BindPaths', 'BindReadOnlyPaths', 'TemporaryFileSystem', 'InaccessiblePaths',
                                  'ExtensionImages', 'ExtensionDirectories', 'MountImages'), '')
        self.props.update(MainPID='42', NeedDaemonReload='no', EnvironmentFiles='',
                          PrivateNetwork='no', NetworkNamespacePath='', JoinsNamespaceOf='',
                          Environment=' '.join(k+'='+v for k, v in self.env.items()),
                          ExecStart='{ path=/opt/sub2api/sub2api ; argv[]=/opt/sub2api/sub2api ; ignore_errors=no ; pid=42 ; code=(null) ; status=0/0 }',
                          ExecStartEx='{ path=/opt/sub2api/sub2api ; argv[]=/opt/sub2api/sub2api ; flags= ; pid=42 ; code=(null) ; status=0/0 }')

    def inspect(self):
        def read_bytes(path):
            if str(path) == '/proc/42/environ':
                return ('\0'.join(k+'='+v for k, v in self.env.items())+'\0').encode()
            if str(path) == '/proc/42/cmdline':
                return b'/opt/sub2api/sub2api\0'
            raise AssertionError('unexpected process read')
        def run(argv):
            return SimpleNamespace(stdout=self.manager_env if argv[1] == 'show-environment' else '\n'.join(k+'='+v for k, v in self.props.items()))
        def namespace_stat(path):
            identity = self.network_namespaces[path]
            if identity is None:
                raise PermissionError('fixture namespace inaccessible')
            return SimpleNamespace(st_dev=1, st_ino=identity)
        with patch('node.run', side_effect=run), patch.object(Path, 'read_bytes', autospec=True, side_effect=read_bytes), \
             patch('node.os.stat', side_effect=namespace_stat):
            return node.environment(self.spec)

    def test_network_namespace_launch_settings_are_rejected(self):
        for name, value in (('PrivateNetwork', 'yes'), ('NetworkNamespacePath', '/run/netns/database-b'),
                            ('JoinsNamespaceOf', 'database-b.service')):
            with self.subTest(property=name):
                previous = self.props[name]
                self.props[name] = value
                with self.assertRaisesRegex(RuntimeError, '^unsupported_service_network_namespace$'):
                    self.inspect()
                self.props[name] = previous

    def test_equal_argv_environment_and_config_cannot_hide_network_namespace_mismatch(self):
        # Everything used by the previous parser is unchanged; localhost points
        # at a different database solely because the live process has another netns.
        self.env['DATABASE_HOST'] = '127.0.0.1'
        self.props['Environment'] = ' '.join(k+'='+v for k, v in self.env.items())
        self.assertEqual(self.inspect()['DATABASE_HOST'], '127.0.0.1')
        self.network_namespaces['/proc/42/ns/net'] = 202
        with self.assertRaisesRegex(RuntimeError, '^service_network_namespace_mismatch$'):
            self.inspect()

    def test_manager_namespace_mismatch_and_unknown_identity_fail_closed(self):
        self.network_namespaces['/proc/1/ns/net'] = 202
        with self.assertRaisesRegex(RuntimeError, '^service_network_namespace_mismatch$'):
            self.inspect()
        self.network_namespaces['/proc/1/ns/net'] = 101
        self.network_namespaces['/proc/42/ns/net'] = None
        with self.assertRaisesRegex(RuntimeError, '^service_network_namespace_unverified$'):
            self.inspect()

    def test_systemd_database_override_is_used_instead_of_ssh_environment(self):
        with patch.dict(os.environ, {'DATABASE_HOST': 'database-a', 'DATABASE_PASSWORD': 'ssh-only'}):
            result = self.inspect()
        self.assertEqual(result['DATABASE_HOST'], 'database-b')
        self.assertNotIn('DATABASE_PASSWORD', result)

    def test_inventory_environment_file_order_must_match_systemd(self):
        self.spec['env_files'] = [str(self.root/'inventory.env')]
        self.props['EnvironmentFiles'] = str(self.root/'service.env')+' (ignore_errors=no)'
        with self.assertRaisesRegex(RuntimeError, '^service_environment_files_mismatch$'):
            self.inspect()

    def test_environment_file_matches_running_database_or_fails_closed(self):
        path = self.root/'service.env'
        self.spec['env_files'] = [str(path)]
        self.props['EnvironmentFiles'] = str(path)+' (ignore_errors=no)'
        path.write_text('DATABASE_HOST=database-b\n')
        self.assertEqual(self.inspect()['DATABASE_HOST'], 'database-b')
        path.write_text('DATABASE_HOST=database-a\n')
        with self.assertRaisesRegex(RuntimeError, '^service_environment_mismatch$'):
            self.inspect()
        path.write_text('DATABASE_HOST="database-b"\n')
        with self.assertRaisesRegex(RuntimeError, '^unsupported_service_environment_file$'):
            self.inspect()

    def test_inline_environment_drift_and_inherited_database_are_rejected(self):
        self.env['DATABASE_HOST'] = 'database-a'
        with self.assertRaisesRegex(RuntimeError, '^service_environment_mismatch$'):
            self.inspect()
        self.env['DATABASE_HOST'] = 'database-b'
        self.env['DATABASE_PASSWORD'] = 'process-only-secret'
        with self.assertRaisesRegex(RuntimeError, '^service_environment_mismatch$'):
            self.inspect()

    def test_unknown_launch_configuration_is_rejected_without_credentials(self):
        for name, value in (('PassEnvironment', 'DATABASE_HOST'), ('NeedDaemonReload', 'yes'),
                            ('ExecStartPre', '/bin/sh secret'), ('RootDirectory', '/other'),
                            ('ExecStartEx', self.props['ExecStartEx'].replace('flags= ;', 'flags=privileged ;'))):
            with self.subTest(property=name):
                previous = self.props[name]
                self.props[name] = value
                with self.assertRaises(RuntimeError) as raised:
                    self.inspect()
                self.assertNotIn('secret', str(raised.exception))
                self.assertNotIn('database-b', str(raised.exception))
                self.props[name] = previous
        self.props.pop('ExecStartEx')
        with self.assertRaisesRegex(RuntimeError, '^unsupported_service_configuration$'):
            self.inspect()

    def test_omitted_unset_forbidden_properties_are_accepted(self):
        # systemd 255+ omits unset properties from `systemctl show` instead of
        # printing them empty; absence must mean unset, not unsupported.
        for name in ('ExecStartPre', 'ExecStartPost', 'ExecStop', 'ExecStopPost', 'ExecCondition',
                     'PassEnvironment', 'UnsetEnvironment', 'PAMName', 'RootDirectory', 'RootImage',
                     'BindPaths', 'BindReadOnlyPaths', 'TemporaryFileSystem', 'InaccessiblePaths',
                     'ExtensionImages', 'ExtensionDirectories', 'MountImages'):
            self.props.pop(name)
        self.assertEqual(self.inspect()['DATABASE_HOST'], 'database-b')

    def test_inventory_paths_must_be_explicit_in_service(self):
        self.spec['config_path'] = '/other/config.yaml'
        with self.assertRaisesRegex(RuntimeError, '^service_config_paths_mismatch$'):
            self.inspect()

    def test_new_manager_database_default_cannot_bypass_running_environment_check(self):
        self.manager_env = 'DATABASE_PASSWORD=manager-only-secret\n'
        with self.assertRaisesRegex(RuntimeError, '^service_environment_mismatch$'):
            self.inspect()


class RecoveryTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.folder = Path(self.tmp.name)
        self.target = self.folder/'target'
        self.target.write_bytes(b'target')
        (self.folder/'recovery').write_bytes(b'recovery')
        (self.folder/'metadata.json').write_text(json.dumps({'old': {'binary_sha256': 'a'*64}, 'binary_sha256': 'b'*64}))
        self.spec = {'binary_path': str(self.target), 'service': 'fixture.service', 'drain_timeout_seconds': 10}

    def test_recovery_reenters_maintenance_and_waits_for_new_stream_before_stop(self):
        events = []
        statuses = iter(({'health': True, 'traffic_control': True, 'maintenance': True, 'active_requests': 1},
                         {'health': True, 'traffic_control': True, 'maintenance': True, 'active_requests': 0},
                         {'health': True}))
        def probe(spec):
            status = next(statuses)
            events.append(('probe', status.get('active_requests')))
            return status
        def run(argv, **kwargs):
            events.append(tuple(argv[:2]))
            return SimpleNamespace(returncode=0)
        with patch('node.artifact_folder', return_value=self.folder), patch('node.digest', return_value='a'*64), \
             patch('node.environment', return_value={}), patch('node.run', side_effect=run), \
             patch('node.maintenance', side_effect=lambda spec, enabled: events.append(('maintenance', enabled))), \
             patch('node.probe', side_effect=probe), patch('node.time.sleep'), patch('node.os.chown'), \
             patch('node.unit', side_effect=[{'MainPID': '0'}, {'MainPID': '42'}]):
            self.assertTrue(node.recover(self.spec, 'task')['recovered'])
        self.assertLess(events.index(('maintenance', True)), events.index(('probe', 1)))
        self.assertLess(events.index(('probe', 1)), events.index(('probe', 0)))
        self.assertLess(events.index(('probe', 0)), events.index(('systemctl', 'stop')))

    def test_recovery_timeout_or_unconfirmed_maintenance_never_stops_or_deletes_artifacts(self):
        for status in ({'health': True, 'traffic_control': True, 'maintenance': True, 'active_requests': 1},
                       {'health': True, 'traffic_control': True, 'maintenance': False, 'active_requests': 0},
                       {'health': False, 'active_requests': 0}):
            with self.subTest(status=status):
                with patch('node.artifact_folder', return_value=self.folder), patch('node.digest', return_value='a'*64), \
                     patch('node.environment', return_value={}), patch('node.run', return_value=SimpleNamespace(returncode=0)) as run, \
                     patch('node.maintenance'), patch('node.probe', return_value=status), \
                     patch('node.time.monotonic', side_effect=[0, 11]):
                    with self.assertRaisesRegex(RuntimeError, 'recovery_drain_timeout_no_force_kill'):
                        node.recover(self.spec, 'task')
                self.assertEqual(run.call_count, 1)
                self.assertEqual(run.call_args.args[0][1], '-check-migrations')
                self.assertTrue((self.folder/'recovery').exists())
                self.assertEqual(self.target.read_bytes(), b'target')

    def test_install_rejects_changed_configuration_before_service_stop(self):
        (self.folder/'sub2api').write_bytes(b'new')
        (self.folder/'config-guard').write_text('original')
        with patch('node.artifact_folder', return_value=self.folder), patch('node.digest', side_effect=['a'*64, 'b'*64]), \
             patch('node.environment', return_value={}), patch('node.configuration_guard', return_value='changed'), patch('node.run') as run:
            with self.assertRaisesRegex(RuntimeError, 'service_configuration_changed_after_preflight'):
                node.install(self.spec, 'task')
            run.assert_not_called()
