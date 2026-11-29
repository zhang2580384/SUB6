import importlib.util
import json
from pathlib import Path
import unittest


def load_module(name, path):
    spec = importlib.util.spec_from_file_location(name, path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


root = Path(__file__).resolve().parents[1]
package = load_module('package_distribution', root / 'maintenance/package-distribution.py')
controller = load_module('managed_controller', root / 'deploy/managed-updater/controller.py')


class DistributionContractTest(unittest.TestCase):
    def test_unreviewed_subscription_schema_is_not_online_eligible(self):
        policy = json.loads((root / 'maintenance/distribution.json').read_text())
        contract = package.managed_upgrade_contract(policy)
        self.assertFalse(contract['rolling_compatible'])
        self.assertEqual('manual-schema-review-required', contract['installation_mode'])
        instance = object.__new__(controller.Controller)
        instance.config = {'current': {'version': '0.1.19',
                           'migrations_fingerprint': controller.PLATFORM_SCHEMA}}
        decision = instance.installation({'version': 'candidate', 'managed_upgrade': contract})
        self.assertFalse(decision['allowed'])
        self.assertEqual('migration_review_required', decision['reason_code'])

    def test_legacy_policy_keeps_existing_contract(self):
        policy = json.loads((root / 'maintenance/distribution.json').read_text())
        policy.pop('rolling_compatible')
        self.assertTrue(package.managed_upgrade_contract(policy)['rolling_compatible'])

    def test_string_boolean_cannot_enable_online_updates(self):
        policy = json.loads((root / 'maintenance/distribution.json').read_text())
        policy['rolling_compatible'] = 'false'
        with self.assertRaises(ValueError):
            package.managed_upgrade_contract(policy)


if __name__ == '__main__':
    unittest.main()
