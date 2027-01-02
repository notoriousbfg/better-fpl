"""Offline penalty-pathway experiment. See docs/penalty-model.md for the input contract."""
import argparse
import gzip
import itertools
import json
import math
from collections import Counter, defaultdict
from datetime import datetime
from pathlib import Path

AWARD_PRIOR = 0.14  # per team-fixture, not P(at least one)
AWARD_EXPOSURE = 20
OUTCOME_PRIOR = {'goal': .78, 'saved': .15, 'miss': .07}
OUTCOME_EXPOSURE = 20
POSITIONS = {'GK': 10, 'DEF': 6, 'MID': 5, 'FWD': 4}
SEASONS = {'2023-24', '2024-25', '2025-26', '2026-27'}
DIRECT = {'penalty_goals', 'penalty_misses', 'penalty_saves'}


def timestamp(s):
    t = datetime.fromisoformat(s.replace('Z', '+00:00'))
    if t.utcoffset() is None:
        raise ValueError('timestamps must contain a UTC offset')
    return t


def require(ok, message):
    if not ok:
        raise ValueError(message)


def is_id(n):
    return type(n) is int and n > 0


def probability(p):
    return type(p) in (float, int) and 0 <= p <= 1


def goal_points(position, season):
    require(season in SEASONS, 'unsupported scoring season')
    return 6 if position == 'GK' and season == '2023-24' else POSITIONS[position]


def combine_points(baseline, forecast, *, basis, embedded=None):
    """Experimental guard: add only to a matching, explicitly excluded point basis.

    All arguments are signed expected points for the same player-fixture. Replacement
    requires the baseline's own three signed direct penalty components, not estimates
    from another model. An opaque total-points forecast cannot be combined.
    """
    require(set(forecast) == DIRECT, 'forecast must contain all three direct penalty terms')
    if basis == 'direct-penalty-excluded' and embedded is None:
        return baseline + sum(forecast.values())
    if basis == 'direct-penalty-included' and embedded is not None and set(embedded) == DIRECT:
        return baseline - sum(embedded.values()) + sum(forecast.values())
    raise ValueError('unsafe points basis: exclude direct penalty terms or supply all embedded terms')


def validate_fixture(f):
    require(f['season'] in SEASONS and is_id(f['fixture']) and is_id(f['gameweek']),
            'invalid season, fixture ID, or gameweek')
    deadline, kickoff, inputs = map(timestamp, (f['deadline'], f['kickoff'], f['inputs_at']))
    require(inputs < deadline < kickoff, 'require inputs_at < deadline < kickoff')
    sides = f['sides']
    require(len(sides) == 2, 'need both fixture sides')
    teams, roster, positions = set(), {}, {}
    for side in sides:
        team = side['team']
        require(is_id(team) and team not in teams, 'invalid/duplicate team')
        teams.add(team)
        candidates, ranks, keepers = set(), set(), side['keepers']
        require(all(map(is_id, keepers)) and len(set(keepers)) == len(keepers), 'invalid/duplicate keeper')
        for c in side['candidates']:
            p, rank, pos = c['player'], c['rank'], c['position']
            require(is_id(p) and p not in candidates and is_id(rank) and rank not in ranks,
                    'invalid/duplicate candidate or penalty rank')
            require(pos in POSITIONS and ((pos == 'GK') == (p in keepers)), 'invalid candidate position')
            positions[p] = pos
            candidates.add(p)
            ranks.add(rank)
        for p in candidates | set(keepers):
            require(p not in roster, 'player listed on both sides')
            roster[p] = team
        positions.update(dict.fromkeys(keepers, 'GK'))
        scenarios = side['scenarios']
        require(scenarios and all(probability(s['p']) for s in scenarios)
                and math.isclose(math.fsum(s['p'] for s in scenarios), 1, rel_tol=0, abs_tol=1e-9),
                'scenario probabilities must sum to one')
        for s in scenarios:
            on, keeper = s['on'], s['keeper']
            require(all(map(is_id, on)) and set(on) <= candidates and len(on) == len(set(on)),
                    'on must contain unique ranked candidates')
            require(keeper is None or (is_id(keeper) and keeper in keepers), 'unknown listed keeper')
            require(set(on) & set(keepers) == ({keeper} & candidates), 'keeper/candidate presence conflicts')
    require(('awards' in f) == ('results_available_at' in f), 'awards and availability must be paired')
    if 'awards' not in f:
        return
    require(timestamp(f['results_available_at']) > kickoff, 'results must be available after kickoff')
    require(isinstance(f['awards'], list), 'awards must be an explicit list (possibly empty)')
    award_ids = set()
    # Track attribution even for players not in the pre-deadline shortlist.
    for a in f['awards']:
        aid, team, taker, pos, outcome, keeper = (a[k] for k in
            ('award', 'team', 'taker', 'taker_position', 'outcome', 'keeper'))
        require(isinstance(aid, str) and aid.strip() and aid not in award_ids, 'invalid/duplicate award ID')
        require(is_id(team) and team in teams and is_id(taker) and pos in POSITIONS and outcome in OUTCOME_PRIOR,
                'invalid award attribution or outcome')
        award_ids.add(aid)
        require(roster.setdefault(taker, team) == team and positions.setdefault(taker, pos) == pos,
                'inconsistent taker team/position')
        if outcome == 'saved':
            other = next(t for t in teams if t != team)
            require(is_id(keeper) and roster.setdefault(keeper, other) == other
                    and positions.setdefault(keeper, 'GK') == 'GK', 'save requires opposing keeper attribution')
        else:
            require(keeper is None, 'keeper attribution is only for saved awards')


def load_events(path):
    data = json.loads(path.read_text())
    require(isinstance(data, dict) and data.get('schema') == 'penalty-events-v1', 'expected penalty-events-v1')
    require(data.get('coverage') == 'complete_including_zero', 'event coverage must include zero-award fixtures')
    require(data['kind'] in ('synthetic', 'observed'), 'kind must be synthetic or observed')
    require(isinstance(data['fixtures'], list) and data['fixtures'], 'no fixtures')
    seen, round_times = set(), {}
    for f in data['fixtures']:
        try:
            validate_fixture(f)
            key = f['season'], f['fixture']
            require(key not in seen, 'duplicate fixture')
            seen.add(key)
            times = tuple(timestamp(f[k]) for k in ('inputs_at', 'deadline'))
            week = f['season'], f['gameweek']
            require(round_times.setdefault(week, times) == times, 'inputs and deadline must be frozen per gameweek')
        except (KeyError, TypeError, ValueError, AttributeError) as exc:
            raise ValueError(f"fixture {f.get('fixture', '?') if isinstance(f, dict) else '?'}: {exc}") from exc
    return data


def eligible_history(fixtures, target):
    # Freeze label availability at the same instant as the forecast inputs.
    cutoff = timestamp(target['inputs_at'])
    return [f for f in fixtures if 'awards' in f and f['season'] == target['season']
            and f['gameweek'] < target['gameweek'] and timestamp(f['results_available_at']) < cutoff]


def shares(side):
    ranked = sorted(side['candidates'], key=lambda c: c['rank'])
    takers = {c['player']: 0. for c in ranked} | {None: 0.}
    keepers = dict.fromkeys([*side['keepers'], None], 0.)
    total = math.fsum(s['p'] for s in side['scenarios'])
    for s in side['scenarios']:
        p = s['p'] / total  # normalize only the permitted floating point roundoff
        taker = next((c['player'] for c in ranked if c['player'] in s['on']), None)
        takers[taker] += p
        keepers[s['keeper']] += p
    return takers, keepers


def forecast(f, fixtures=()):
    history = eligible_history(fixtures, f)
    games, awards, outcomes = Counter(), Counter(), Counter()
    for h in history:
        games.update(s['team'] for s in h['sides'])
        awards.update(a['team'] for a in h['awards'])
        outcomes.update(a['outcome'] for a in h['awards'])
    q = {k: (OUTCOME_EXPOSURE * prior + outcomes[k]) / (OUTCOME_EXPOSURE + outcomes.total())
         for k, prior in OUTCOME_PRIOR.items()}
    teams, points = {}, defaultdict(lambda: dict.fromkeys(sorted(DIRECT), 0.))
    distributions = [shares(s) for s in f['sides']]
    for idx, s in enumerate(f['sides']):
        team = s['team']
        takers, _ = distributions[idx]
        _, opposing_keepers = distributions[1 - idx]
        rate = (AWARD_EXPOSURE * AWARD_PRIOR + awards[team]) / (AWARD_EXPOSURE + games[team])
        teams[team] = {
            'expected_awards': rate, 'probability_any_award_poisson': -math.expm1(-rate),
            'prior_team_fixtures_observed': games[team],
            'prior_team_awards_observed': awards[team],
            'taker_share': {p: v for p, v in takers.items() if p is not None},
            'unassigned_taker_share': takers[None],
            'opposing_keeper_share': {p: v for p, v in opposing_keepers.items() if p is not None},
            'unassigned_opposing_keeper_share': opposing_keepers[None],
        }
        for c in s['candidates']:
            p = c['player']
            attempts = rate * takers[p]
            points[p]['penalty_goals'] = attempts * q['goal'] * goal_points(c['position'], f['season'])
            points[p]['penalty_misses'] = attempts * (q['saved'] + q['miss']) * -2
        for p, share in opposing_keepers.items():
            if p is not None:
                points[p]['penalty_saves'] = rate * q['saved'] * share * 5
    return {'season': f['season'], 'fixture': f['fixture'], 'gameweek': f['gameweek'], 'deadline': f['deadline'],
            'inputs_at': f['inputs_at'], 'history_fixtures': len(history), 'history_awards': outcomes.total(),
            'outcome_per_award': q, 'teams': teams,
            'players': {p: {'direct_terms': terms, 'direct_total': sum(terms.values())}
                        for p, terms in points.items()}}


def evaluate(data):
    fixtures = data['fixtures']
    observed = [f for f in fixtures if 'awards' in f]
    require(observed, 'evaluation requires completed fixtures with explicit awards')
    reports = {}
    for label, history in [('rolling', observed), ('fixed_prior', ())]:
        errors, n = Counter(), Counter()
        for f in observed:
            pred = forecast(f, history)
            awards = Counter(a['team'] for a in f['awards'])
            actual = Counter()
            for team, t in pred['teams'].items():
                rate, count = t['expected_awards'], awards[team]
                errors['award_count_poisson_nll'] += rate - count * math.log(rate) + math.lgamma(count + 1)
                n['award_count_poisson_nll'] += 1
            for a in f['awards']:
                outcome, p = a['outcome'], a['taker']
                actual[p] += goal_points(a['taker_position'], f['season']) if outcome == 'goal' else -2
                if outcome == 'saved':
                    actual[a['keeper']] += 5
                errors['outcome_log_loss'] -= math.log(pred['outcome_per_award'][outcome])
                t = pred['teams'][a['team']]
                share = t['taker_share'].get(p, t['unassigned_taker_share'])
                errors['taker_log_loss'] -= math.log(max(1e-12, share))  # unlisted is one category
                n.update(['outcome_log_loss', 'taker_log_loss'])
            for p in actual.keys() | pred['players'].keys():
                errors['direct_points_mae'] += abs(pred['players'].get(p, {}).get('direct_total', 0) - actual[p])
                n['direct_points_mae'] += 1
        reports[label] = {k: {'mean': errors[k] / n[k] if n[k] else None, 'n': n[k]}
                          for k in ('award_count_poisson_nll', 'outcome_log_loss', 'taker_log_loss', 'direct_points_mae')}
    return {'kind': data['kind'], 'completed_fixtures': len(observed), 'metrics': reports}


def snapshot_forecast(snapshot_path, config_path):
    with gzip.open(snapshot_path, 'rt', encoding='utf-8') as stream:
        snap = json.load(stream)
    config = json.loads(config_path.read_text())
    require(snap['upcoming_round'] == config['gameweek'], 'snapshot round does not match example fixture')
    deadline = timestamp(snap['upcoming_deadline'])
    start = deadline.year - (deadline.month < 7)
    require(config['season'] == f'{start}-{(start + 1) % 100:02}', 'snapshot season does not match fixture')
    players = snap['players']
    f = {k: config[k] for k in ('season', 'fixture', 'gameweek', 'kickoff')}
    f.update(deadline=snap['upcoming_deadline'], inputs_at=snap['captured_at'], sides=[])
    for side in config['sides']:
        team, roles, keeper_rows = side['team'], side['candidates'], side['keepers']
        candidates = {r['player']: r for r in roles}
        keepers = {r['player']: r['p'] for r in keeper_rows}
        require(len(candidates) == len(roles) and len(keepers) == len(keeper_rows), 'duplicate snapshot assumptions')
        ranked = {r['id']: r['penalties_order'] for r in players.values()
                  if r['team'] == team and r['penalties_order'] is not None}
        require(candidates.keys() == ranked.keys(), 'snapshot assumptions must cover exactly the ranked takers')
        require(all(players[str(p)]['team'] == team for p in keepers), 'keeper not on snapshot team')
        outfield = [p for p, r in candidates.items() if r['position'] != 'GK']
        require(all(probability(candidates[p]['p']) for p in outfield), 'invalid candidate presence prior')
        require(all(probability(p) for p in keepers.values()) and math.fsum(keepers.values()) <= 1,
                'invalid keeper presence priors')
        scenarios = []
        for flags in itertools.product((False, True), repeat=len(outfield)):
            on = [p for p, present in zip(outfield, flags) if present]
            weight = math.prod(candidates[p]['p'] if present else 1 - candidates[p]['p']
                               for p, present in zip(outfield, flags))
            for keeper, p in [*keepers.items(), (None, 1 - math.fsum(keepers.values()))]:
                scenarios.append({'p': p * weight, 'on': on + ([keeper] if keeper in candidates else []),
                                  'keeper': keeper})
        f['sides'].append({'team': team, 'keepers': list(keepers), 'scenarios': scenarios, 'candidates': [
            {'player': p, 'position': r['position'], 'rank': ranked[p]} for p, r in candidates.items()]})
    validate_fixture(f)
    result = forecast(f)
    result['kind'] = 'snapshot_with_assumed_priors'
    for p, row in result['players'].items():
        metadata = players[str(p)]
        row.update(name=metadata['web_name'], team=metadata['team'], status=metadata['status'],
                   penalty_rank=metadata['penalties_order'])
    return result


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest='mode', required=True)
    sub.add_parser('evaluate').add_argument('events', type=Path)
    predict = sub.add_parser('forecast')
    predict.add_argument('events', type=Path)
    predict.add_argument('season')
    predict.add_argument('fixture', type=int)
    snapshot = sub.add_parser('snapshot')
    snapshot.add_argument('snapshot', type=Path)
    snapshot.add_argument('assumptions', type=Path)
    args = parser.parse_args()
    try:
        if args.mode == 'snapshot':
            result = snapshot_forecast(args.snapshot, args.assumptions)
        else:
            data = load_events(args.events)
            if args.mode == 'evaluate':
                result = evaluate(data)
            else:
                target = next((f for f in data['fixtures'] if (f['season'], f['fixture']) ==
                               (args.season, args.fixture)), None)
                require(target is not None, 'target fixture not found')
                result = forecast(target, data['fixtures']) | {'kind': data['kind']}
        print(json.dumps(result, allow_nan=False, indent=2))
    except (OSError, KeyError, TypeError, ValueError, AttributeError) as exc:
        parser.exit(2, f'penalty model: {exc}\n')


if __name__ == '__main__':
    main()
