"""Source-only checks for storage compatibility in historical comparison trees."""
import importlib.util
import subprocess
import tempfile
import unittest
from pathlib import Path

SPEC = importlib.util.spec_from_file_location('compat', Path(__file__).with_name('prepare-openai-usage-red-compat.py'))
COMPAT = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(COMPAT)
ROOT = Path(__file__).resolve().parents[2]


class UsageCompatibilityTest(unittest.TestCase):
    def test_original_executable_bytes_and_fields_are_preserved(self):
        for baseline in ('f895ea743f34a4c4ab6c9d01c01e13c931625a6e', '6df0cd5bb0ce4d774d34004008f9dd661d236468'):
            with self.subTest(baseline=baseline), tempfile.TemporaryDirectory() as temp:
                tree = Path(temp) / 'tree'
                subprocess.run(['git', 'init', '-q', str(tree)], check=True, capture_output=True)
                # A shallow clone can omit detached historical fetches. Share
                # the already-verified object store directly, without copying
                # refs or authentication settings from the source checkout.
                objects = subprocess.check_output(['git', '-C', str(ROOT), 'rev-parse', '--git-path', 'objects'], text=True).strip()
                objects = (ROOT / objects).resolve()
                (tree / '.git/objects/info/alternates').write_text(str(objects) + '\n')
                original = subprocess.check_output(['git', '-C', str(tree), 'show', baseline + ':' + COMPAT.TARGET])
                target = tree / COMPAT.TARGET
                target.parent.mkdir(parents=True)
                target.write_bytes(original)
                result = COMPAT.prepare(tree, baseline)
                restored = target.read_bytes()
                for layer in reversed(result['added_storage']):
                    if layer:
                        restored = restored.replace(layer.encode(), b'', 1)
                self.assertEqual(original, restored)
                self.assertTrue(result['historical_bytes_preserved'])
                for name, _ in COMPAT.FIELDS:
                    self.assertEqual(1, target.read_text().count(name))
                # A second application or a dirty source must not be accepted.
                with self.assertRaises(ValueError):
                    COMPAT.prepare(tree, baseline)
                target.write_bytes(original + b'\n// unexpected edit\n')
                with self.assertRaises(ValueError):
                    COMPAT.prepare(tree, baseline)
                self.assertEqual(original + b'\n// unexpected edit\n', target.read_bytes())

    def test_retired_borrow_compat_is_scoped_to_old_callers(self):
        with tempfile.TemporaryDirectory() as temp:
            service = Path(temp) / 'backend/internal/service'
            service.mkdir(parents=True)
            target = service / 'openai_gateway_service.go'
            target.write_text('package service\n')
            self.assertFalse(COMPAT.prepare_retired_borrow(temp)['created'])
            target.write_text('package service\n// AstraTicketLifecycle UnifiedAstraTicketsEnabled historical registration\n')
            original = target.read_bytes()
            result = COMPAT.prepare_retired_borrow(temp)
            self.assertTrue(result['created'])
            self.assertEqual(target.read_bytes(), original)
            self.assertIn('return false', Path(result['path']).read_text())
            self.assertFalse(COMPAT.prepare_retired_borrow(temp)['created'])
            (service / 'astra_ticket_lifecycle.go').write_text('package service\n')
            self.assertFalse(COMPAT.prepare_retired_borrow(temp)['created'])

    def test_retired_observer_status_fields_do_not_add_runtime_behavior(self):
        with tempfile.TemporaryDirectory() as temp:
            service = Path(temp) / 'backend/internal/service'
            service.mkdir(parents=True)
            source = service / 'account_test_service.go'
            source.write_text('package service\n// AstraSetupStatus AstraGatewayTestResult\n')
            original = source.read_bytes()
            result = COMPAT.prepare_retired_borrow(temp)
            text = Path(result['path']).read_text()
            self.assertIn('type AstraSetupStatus struct{}', text)
            self.assertIn('type AstraGatewayTestResult struct{}', text)
            self.assertNotIn('import "context"', text)
            self.assertEqual(original, source.read_bytes())


if __name__ == '__main__':
    unittest.main()
