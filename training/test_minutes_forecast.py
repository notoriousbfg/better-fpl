import unittest

from training.minutes_forecast import forecasts


class MinutesTest(unittest.TestCase):
    def test_cutoff_double_and_deferred_result(self):
        def row(gw, day, minutes):
            return dict(round=gw, element=1, position=2, minutes=minutes,
                        kickoff_time=f'2025-08-{day:02d}T12:00:00Z')

        rows = [row(1, 1, 90), row(1, 15, 0), row(2, 8, 0), row(2, 10, 60)]
        out = list(forecasts(rows))
        self.assertEqual(out[0][1], [1/3] * 3)
        self.assertEqual(out[2][1], out[3][1])
        self.assertEqual(out[2][2], [0.25, 0.25, 0.5])
        self.assertAlmostEqual(out[2][1][2], 2/3)
        self.assertAlmostEqual(sum(out[2][1]), 1)
