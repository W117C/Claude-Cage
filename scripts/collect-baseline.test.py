import importlib.util
from pathlib import Path
import subprocess
import unittest
from unittest.mock import patch

spec = importlib.util.spec_from_file_location('baseline', Path(__file__).with_name('collect-baseline.py'))
baseline = importlib.util.module_from_spec(spec)
spec.loader.exec_module(baseline)


class GuardLatency(unittest.TestCase):
    def measure(self, *cases):
        output = ''.join(f'BenchmarkGuardHolds/{case}-8 100 500 ns/op {n} p50-ns/op {n+10} p99-ns/op\n'
                         for n, case in enumerate(cases, 1))
        with patch.object(baseline, 'run', return_value=subprocess.CompletedProcess([], 0, stdout=output)):
            return baseline.guard_latency()

    def test_last_round_uses_both_percentiles_from_the_same_run(self):
        data = self.measure('entries=25000', 'entries=25000', 'dirs=128', 'dirs=128')
        self.assertEqual((data['p50_ns'], data['p99_ns']), (2, 12))
        self.assertEqual((data['branched']['p50_ns'], data['branched']['p99_ns']), (4, 14))

    def test_incomplete_round_is_unavailable(self):
        self.assertFalse(self.measure('entries=25000', 'entries=25000', 'dirs=128')['available'])


if __name__ == '__main__':
    unittest.main()
