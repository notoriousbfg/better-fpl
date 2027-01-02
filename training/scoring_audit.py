"""Reconcile recorded FPL outcomes, not pre-deadline predictions (stdlib only)."""
import argparse
import json
from collections import Counter, defaultdict
from pathlib import Path

SEASONS = ('2023-24', '2024-25', '2025-26')
POSITIONS = {1: 'GK', 2: 'DEF', 3: 'MID', 4: 'FWD'}


def ledger(row, season):
    """Signed player-fixture points. None means a required outcome is missing."""
    if season not in SEASONS:
        raise ValueError(f'Unsupported scoring season: {season}')
    pos = POSITIONS[row['position']]

    def score(field, fn):
        value = row.get(field)
        return None if value is None else fn(value)

    goal = {'GK': 6 if season == '2023-24' else 10, 'DEF': 6, 'MID': 5, 'FWD': 4}[pos]
    cs = {'GK': 4, 'DEF': 4, 'MID': 1, 'FWD': 0}[pos]
    parts = {
        'appearance': score('minutes', lambda n: int(n > 0) + int(n >= 60)),
        'goals': score('goals_scored', lambda n: goal * n),
        'assists': score('assists', lambda n: 3 * n),
        # clean_sheets is the player's awarded outcome, not the team scoreline.
        'clean_sheets': score('clean_sheets', lambda n: cs * n) if cs else 0,
        'conceded': score('goals_conceded', lambda n: -(n // 2)) if pos in ('GK', 'DEF') else 0,
        'saves': score('saves', lambda n: n // 3) if pos == 'GK' else 0,
        'penalties_saved': score('penalties_saved', lambda n: 5 * n),
        'penalties_missed': score('penalties_missed', lambda n: -2 * n),
        'own_goals': score('own_goals', lambda n: -2 * n),
        'yellow_cards': score('yellow_cards', lambda n: -n),
        'red_cards': score('red_cards', lambda n: -3 * n),
        'bonus': row.get('bonus'),
    }
    if season == '2025-26' and pos != 'GK':
        parts['defensive_contribution'] = score('defensive_contribution', lambda n: 2 * int(n >= (10 if pos == 'DEF' else 12)))
    return parts


def audit(data):
    season = data['season']
    stats = defaultdict(Counter)
    totals = defaultdict(Counter)
    missing = defaultdict(Counter)
    examples = []
    for row in data['rows']:
        pos = POSITIONS[row['position']]
        parts = ledger(row, season)
        gaps = [k for k, v in parts.items() if v is None]
        known = {k: v for k, v in parts.items() if v is not None}
        delta = row['total_points'] - sum(known.values())
        stats[pos]['rows'] += 1
        stats[pos]['incomplete' if gaps else 'mismatch' if delta else 'exact'] += 1
        stats[pos]['unexplained_net'] += delta
        stats[pos]['unexplained_abs'] += abs(delta)
        totals[pos].update(known)
        missing[pos].update(gaps)
        if delta and len(examples) < 5:
            examples.append(dict(element=row['element'], fixture=row['fixture'], official=row['total_points'], known=known, delta=delta, missing=gaps))
    return dict(season=season, by_position=stats, known_component_points=totals,
                missing_component_rows=missing, example_residuals=examples)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('cache', type=Path, help='one data/historical/<season>.json cache')
    args = parser.parse_args()
    print(json.dumps(audit(json.loads(args.cache.read_text())), indent=2))
