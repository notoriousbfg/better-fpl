"""Offline tests for the penalty prototype and its bundled examples."""
from copy import deepcopy
import json
import math
from pathlib import Path
from tempfile import TemporaryDirectory
import unittest

from training.penalty_model import (combine_points, evaluate, forecast, goal_points, load_events,
                                    snapshot_forecast, validate_fixture)

TRAINING = Path(__file__).resolve().parent
EVENTS = TRAINING / 'penalty_synthetic_events.json'


class PenaltyModelTests(unittest.TestCase):
    def setUp(self):
        self.data = load_events(EVENTS)
        self.fixtures = self.data['fixtures']

    def test_priority_availability_and_direct_scoring(self):
        result = forecast(self.fixtures[1])
        side = result['teams'][1]
        self.assertAlmostEqual(side['expected_awards'], .14)
        self.assertAlmostEqual(side['probability_any_award_poisson'], .1306417646)
        self.assertAlmostEqual(side['taker_share'][11], .6)  # outranks 12 when both are on
        self.assertAlmostEqual(side['taker_share'][12], .3)
        self.assertAlmostEqual(sum(side['taker_share'].values()) + side['unassigned_taker_share'], 1)
        self.assertAlmostEqual(sum(side['opposing_keeper_share'].values()) + side['unassigned_opposing_keeper_share'], 1)
        p11 = result['players'][11]['direct_terms']
        self.assertAlmostEqual(p11['penalty_goals'], .14 * .6 * .78 * 5)
        self.assertAlmostEqual(p11['penalty_misses'], -.14 * .6 * (.15 + .07) * 2)
        self.assertAlmostEqual(result['players'][12]['direct_terms']['penalty_goals'], .14 * .3 * .78 * 4)
        self.assertAlmostEqual(result['players'][29]['direct_terms']['penalty_saves'], .14 * .9 * .15 * 5)
        self.assertEqual(result['teams'][2]['unassigned_taker_share'], 1)
        self.assertEqual([goal_points(p, '2026-27') for p in ['GK', 'DEF', 'MID', 'FWD']], [10, 6, 5, 4])
        self.assertEqual(goal_points('GK', '2023-24'), 6)

    def test_zero_exposure_multiple_awards_and_cutoff(self):
        target = self.fixtures[-1]
        result = forecast(target, self.fixtures)
        self.assertEqual(result['history_fixtures'], 2)  # includes zero-award fixture 901
        self.assertEqual(result['history_awards'], 2)  # goal and save, neither duplicated
        self.assertAlmostEqual(result['teams'][1]['expected_awards'], (20 * .14 + 2) / 22)
        self.assertAlmostEqual(result['teams'][2]['expected_awards'], 20 * .14 / 22)
        self.assertAlmostEqual(result['outcome_per_award']['saved'], (20 * .15 + 1) / 22)
        self.assertAlmostEqual(sum(result['outcome_per_award'].values()), 1)
        self.assertEqual(forecast(target, self.fixtures[:2]), result)
        for available in [target['inputs_at'], '2025-08-29T13:00:00Z', target['deadline']]:
            edited = [dict(h, results_available_at=available) if h['fixture'] == 902 else h for h in self.fixtures]
            denied = forecast(target, edited)
            self.assertEqual(denied['history_fixtures'], 1)
            self.assertEqual(denied['history_awards'], 0)
        # Target labels cannot feed the target rate, including if passed by a caller directly.
        self.assertEqual(forecast(self.fixtures[1], self.fixtures), forecast(self.fixtures[1], self.fixtures[:1]))

    def test_double_uses_one_cutoff_and_earlier_gameweeks_only(self):
        target = self.fixtures[-1]
        early_same_round = dict(self.fixtures[2], results_available_at='2025-08-29T11:00:00Z')
        self.assertEqual(forecast(target, [early_same_round])['history_fixtures'], 0)
        with TemporaryDirectory() as folder:
            p = Path(folder) / 'different_cutoff.json'
            alternate = dict(target, inputs_at='2025-08-29T13:00:00Z')
            p.write_text(json.dumps(dict(self.data, fixtures=[*self.fixtures[:3], alternate])))
            with self.assertRaisesRegex(ValueError, 'frozen per gameweek'):
                load_events(p)

    def test_invalid_inputs(self):
        bad = deepcopy(self.fixtures[1])
        bad['inputs_at'] = bad['deadline']
        with self.assertRaisesRegex(ValueError, 'inputs_at < deadline'):
            validate_fixture(bad)
        bad = deepcopy(self.fixtures[1])
        bad['awards'][1]['keeper'] = None
        with self.assertRaisesRegex(ValueError, 'opposing keeper'):
            validate_fixture(bad)
        bad = deepcopy(self.fixtures[1])
        bad['awards'][1]['award'] = bad['awards'][0]['award']
        with self.assertRaisesRegex(ValueError, 'duplicate award'):
            validate_fixture(bad)
        bad = deepcopy(self.fixtures[1])
        bad['sides'][0]['scenarios'].pop()
        with self.assertRaisesRegex(ValueError, 'sum to one'):
            validate_fixture(bad)
        with TemporaryDirectory() as folder:
            p = Path(folder) / 'incomplete_penalty_events.json'
            p.write_text(json.dumps(dict(self.data, coverage='partial')))
            with self.assertRaisesRegex(ValueError, 'include zero'):
                load_events(p)

    def test_double_counting_guard(self):
        new = dict(penalty_goals=.4, penalty_misses=-.1, penalty_saves=0.)
        embedded = dict(penalty_goals=.2, penalty_misses=-.02, penalty_saves=0.)
        with self.assertRaisesRegex(ValueError, 'unsafe points basis'):
            combine_points(4, new, basis='opaque-total')
        with self.assertRaisesRegex(ValueError, 'unsafe points basis'):
            combine_points(4, new, basis='direct-penalty-included', embedded={'penalty_goals': .2})
        with self.assertRaisesRegex(ValueError, 'unsafe points basis'):
            combine_points(4, new, basis='direct-penalty-excluded', embedded=embedded)
        self.assertAlmostEqual(combine_points(4, new, basis='direct-penalty-excluded'), 4.3)
        self.assertAlmostEqual(combine_points(4, new, basis='direct-penalty-included', embedded=embedded), 4.12)

    def test_synthetic_evaluation(self):
        result = evaluate(self.data)
        self.assertEqual(result['kind'], 'synthetic')
        self.assertEqual(result['completed_fixtures'], 3)
        rolling = result['metrics']['rolling']
        self.assertEqual(rolling['award_count_poisson_nll']['n'], 6)
        self.assertEqual(rolling['outcome_log_loss']['n'], 3)
        self.assertAlmostEqual(rolling['taker_log_loss']['mean'], -(math.log(.6) + math.log(.3)) / 3)
        self.assertEqual(rolling['direct_points_mae']['n'], 11)

    def test_dated_snapshot(self):
        path = TRAINING.parent / 'data/snapshots/2026/20270102T163304.013760395Z-gw20.json.gz'
        result = snapshot_forecast(path, TRAINING / 'penalty_snapshot_example.json')
        self.assertEqual(result['gameweek'], 20)
        self.assertEqual(result['history_fixtures'], 0)
        self.assertEqual(result['players'][12]['name'], 'Saka')
        self.assertAlmostEqual(result['players'][12]['direct_total'], .38752)
        self.assertAlmostEqual(result['teams'][1]['unassigned_taker_share'], .0196)
        self.assertAlmostEqual(result['players'][1]['direct_total'], .09975)


if __name__ == '__main__':
    unittest.main()
