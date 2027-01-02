import unittest

from training.scoring_audit import audit, ledger


class LedgerTest(unittest.TestCase):
    def test_goalkeeper_season_change_and_bands(self):
        row = dict(position=1, goals_scored=1, minutes=59, goals_conceded=3, saves=5)
        old = ledger(row, '2023-24')
        self.assertEqual([old[k] for k in ('goals', 'appearance', 'conceded', 'saves')], [6, 1, -1, 1])
        row['minutes'] = 60
        newer = ledger(row, '2024-25')
        self.assertEqual((newer['goals'], newer['appearance']), (10, 2))

    def test_defensive_thresholds(self):
        for pos, count, expected in [(2, 9, 0), (2, 10, 2), (3, 11, 0), (4, 12, 2)]:
            row = dict(position=pos, defensive_contribution=count)
            self.assertEqual(ledger(row, '2025-26')['defensive_contribution'], expected)
            self.assertNotIn('defensive_contribution', ledger(row, '2024-25'))

    def test_missing_is_not_a_verified_zero(self):
        row = dict(position=2, minutes=0, element=7, fixture=9, total_points=0)
        result = audit(dict(season='2025-26', rows=[row]))
        self.assertEqual(result['by_position']['DEF']['incomplete'], 1)
        self.assertEqual(result['by_position']['DEF']['exact'], 0)
        self.assertEqual(result['missing_component_rows']['DEF']['defensive_contribution'], 1)
