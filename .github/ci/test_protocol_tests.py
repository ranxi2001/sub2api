from pathlib import Path
import sys
import tempfile
import unittest
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).parent))
import protocol_tests as runner


class ProtocolGateTests(unittest.TestCase):
    def execute(self, result, files=True):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            (root / 'protocol_test.go').write_text('func TestProtocol(t *testing.T) {}\n')
            base = {'fixture': {'Dir': temporary, 'TestGoFiles': ['ordinary_test.go']}}
            tagged = {'fixture': {'Dir': temporary, 'TestGoFiles':
                                 ['ordinary_test.go', 'protocol_test.go'] if files else ['ordinary_test.go']}}
            with patch.object(runner, 'packages', side_effect=[base, tagged]), \
                    patch.object(runner, 'run_command', return_value=result), \
                    patch.object(sys, 'argv', ['protocol_tests.py', 'ownership', '--output', temporary]):
                return runner.main()

    def test_success_requires_discovered_test_to_pass(self):
        self.assertEqual(self.execute({'exit_code': 0, 'events':
                                      [{'Action': 'pass', 'Test': 'TestProtocol'}]}), 0)

    def test_empty_skipped_or_only_child_events_fail(self):
        for events in ([], [{'Action': 'skip', 'Test': 'TestProtocol'}],
                       [{'Action': 'pass', 'Test': 'TestProtocol/child'}]):
            with self.subTest(events=events):
                self.assertEqual(self.execute({'exit_code': 0, 'events': events}), 1)

    def test_compilation_or_race_failure_cannot_be_hidden_by_pass_events(self):
        self.assertEqual(self.execute({'exit_code': 1, 'events':
                                      [{'Action': 'pass', 'Test': 'TestProtocol'}]}), 1)

    def test_missing_tag_suite_is_an_error(self):
        with self.assertRaisesRegex(RuntimeError, 'No protocol tests'):
            self.execute({'exit_code': 0, 'events': []}, files=False)


if __name__ == '__main__':
    unittest.main()
