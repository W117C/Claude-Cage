import importlib.util
from pathlib import Path
import unittest

spec = importlib.util.spec_from_file_location('bench_guest_probe', Path(__file__).with_name('bench-guest-probe.py'))
probe = importlib.util.module_from_spec(spec)
spec.loader.exec_module(probe)

BROWSER_DISPLAY = '/usr/bin/Xtigervnc :77 -geometry 2880x1800 -depth 24 -rfbport 15900 -localhost -AlwaysShared'
DESKTOP_DISPLAY = 'Xtigervnc :78 -geometry 1600x1000 -depth 24 -rfbport -1 -rfbunixpath /run/cage-desktop/vnc.sock'


class Classification(unittest.TestCase):
    def test_each_kind_of_process(self):
        for command, kind in {
            BROWSER_DISPLAY: 'display server',
            '/usr/lib/chromium/chromium --type=renderer --lang=en-US': 'browser',
            '/opt/claude-desktop/claude-desktop --type=gpu-process': 'claude desktop',
            '/usr/lib/node_modules/code-server/lib/node /usr/lib/code-server': 'editor',
            'claude --resume': 'claude code',
            '/home/cage/.local/bin/claude': 'claude code',
            '/usr/bin/python3 /usr/local/bin/cage-desktop-files': 'other',
            'sshd: cage@notty': 'other',
        }.items():
            self.assertEqual(probe.classify(command), kind, command)


class Parsing(unittest.TestCase):
    def test_cpu_ticks_survive_a_name_with_spaces_and_parentheses(self):
        line = '4126 (Web Content (x)) S 4119 4119 4119 0 -1 4194304 12834 653 69 3 11 6 0 0 20 0 1 0 1315 116703232 5089'
        self.assertEqual(probe.parse_stat(line), 17)

    def test_display_endpoints(self):
        self.assertEqual(probe.parse_display(BROWSER_DISPLAY), {'display': ':77', 'geometry': '2880x1800', 'tcp_port': 15900})
        self.assertEqual(probe.parse_display(DESKTOP_DISPLAY), {'display': ':78', 'geometry': '1600x1000', 'tcp_port': None})

    def test_bytes_sent_are_summed_over_viewers(self):
        text = (
            'ESTAB 0 0 127.0.0.1:15900 127.0.0.1:40112\n\t cubic rto:204 bytes_sent:1500 bytes_acked:1500 bytes_received:90\n'
            'ESTAB 0 0 127.0.0.1:15900 127.0.0.1:40118\n\t cubic rto:204 bytes_sent:500 bytes_acked:400\n'
        )
        self.assertEqual(probe.parse_sent(text), (2, 2000))
        self.assertEqual(probe.parse_sent(''), (0, 0))


class Summary(unittest.TestCase):
    def test_cpu_is_the_difference_between_two_snapshots(self):
        ticks = probe.TICKS
        before = {
            1: {'command': BROWSER_DISPLAY, 'ticks': 10 * ticks, 'resident': 50},
            2: {'command': '/usr/lib/chromium/chromium', 'ticks': 0, 'resident': 300},
            3: {'command': 'bash', 'ticks': 5, 'resident': 1},
        }
        after = {
            1: {'command': BROWSER_DISPLAY, 'ticks': 12 * ticks, 'resident': 60},
            2: {'command': '/usr/lib/chromium/chromium', 'ticks': 5 * ticks, 'resident': 400},
            # Started during the window: all of its time counts.
            4: {'command': '/usr/lib/chromium/chromium --type=renderer', 'ticks': ticks, 'resident': 100},
        }
        kinds, displays = probe.summarize(before, after, 10)
        # The kinds are ordered by what they cost: the PSS, which counts a
        # shared page once. The snapshot has no rollup sizes, so both kinds
        # cost nothing in PSS and the order follows the resident size.
        self.assertEqual([kind['kind'] for kind in kinds], ['browser', 'display server'])
        browser = kinds[0]
        self.assertEqual(browser['processes'], 2)
        self.assertEqual(browser['resident_bytes'], 500)
        self.assertEqual(browser['pss_bytes'], 0)
        self.assertEqual(browser['private_bytes'], 0)
        self.assertEqual(browser['swap_bytes'], 0)
        self.assertEqual(browser['cpu_cores'], 0.6)
        self.assertEqual(kinds[1]['processes'], 1)
        self.assertEqual(kinds[1]['resident_bytes'], 60)
        self.assertEqual(kinds[1]['cpu_cores'], 0.2)
        self.assertEqual(displays, [{'display': ':77', 'geometry': '2880x1800', 'tcp_port': 15900, 'cpu_cores': 0.2}])

    def test_pss_totals_are_kept_apart_from_the_resident_sum(self):
        # Two processes share one page. The resident sum counts it twice; the
        # PSS total divides it, so the page is counted once.
        before = {}
        after = {
            1: {'command': BROWSER_DISPLAY, 'ticks': 0, 'resident': 100, 'pss': 60,
                'private': 40, 'swap': 0},
            2: {'command': '/usr/lib/chromium/chromium', 'ticks': 0, 'resident': 100,
                'pss': 60, 'private': 40, 'swap': 0},
        }
        kinds, _ = probe.summarize(before, after, 10)
        browser = next(kind for kind in kinds if kind['kind'] == 'browser')
        self.assertEqual(browser['resident_bytes'], 100)
        self.assertEqual(browser['pss_bytes'], 60)
        self.assertEqual(browser['private_bytes'], 40)
        # The summed resident size is larger than the PSS total: the shared
        # page is counted twice in the first and once in the second.
        self.assertGreater(browser['resident_bytes'], browser['pss_bytes'])


class Rollup(unittest.TestCase):
    def test_the_sizes_are_read_in_bytes(self):
        text = (
            '55e14b1f000-55e14b400000 r--p 00000000 08:01 1234 /usr/bin/foo\n'
            'Rss:                  100 kB\n'
            'Pss:                   60 kB\n'
            'Private_Clean:         40 kB\n'
            'Private_Dirty:          5 kB\n'
            'Swap:                   0 kB\n'
        )
        values = probe.parse_rollup(text)
        self.assertEqual(values['Rss'], 100 * 1024)
        self.assertEqual(values['Pss'], 60 * 1024)
        self.assertEqual(values['Private_Clean'], 40 * 1024)
        self.assertEqual(values['Private_Dirty'], 5 * 1024)
        self.assertEqual(values['Swap'], 0)

    def test_a_missing_size_is_not_invented(self):
        values = probe.parse_rollup('Rss: 10 kB\n')
        self.assertNotIn('Pss', values)
        self.assertEqual(values['Rss'], 10 * 1024)


class PidMap(unittest.TestCase):
    def test_every_process_is_named_with_what_it_costs(self):
        after = {
            7: {'command': BROWSER_DISPLAY, 'ticks': 0, 'resident': 100, 'pss': 60,
                'private': 40, 'swap': 0},
            9: {'command': '/usr/bin/node /usr/local/lib/browser-agent.mjs', 'ticks': 0,
                'resident': 30, 'pss': 20, 'private': 20, 'swap': 2},
        }
        entries = probe.pid_map(after)
        self.assertEqual([entry['pid'] for entry in entries], [7, 9])
        self.assertEqual(entries[0]['kind'], 'display server')
        self.assertEqual(entries[0]['pss_bytes'], 60)
        self.assertEqual(entries[1]['kind'], 'other')
        self.assertEqual(entries[1]['swap_bytes'], 2)


if __name__ == '__main__':
    unittest.main()
