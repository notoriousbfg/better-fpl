"""Offline, deadline-frozen comparison. See docs/component-backtest.md."""
import argparse
import json
from pathlib import Path

import numpy as np
import pandas as pd
import lightgbm as lgb
import xgboost as xgb

from scoring_audit import ledger
from train import XGB_PARAMS, LGB_PARAMS

KEY = ['season', 'round', 'element', 'fixture']
MIN = ['p_zero', 'p_cameo', 'p_60_plus']
ATT = ['xp_goals', 'xp_assists', 'xp_clean_sheets', 'xp_conceded']
DEF = ['xp_saves', 'xp_defensive_contribution']
OTHER = ['xp_bonus', 'xp_cards', 'xp_own_goals', 'xp_penalties_saved', 'xp_penalties_missed']
PARTS = ATT + DEF + OTHER


def labels(r, season):
    p = ledger(r, season)
    if any(v is None for v in p.values()) or sum(p.values()) != r['total_points']:
        raise ValueError(f"Incomplete ledger for {season} fixture {r['fixture']} element {r['element']}; refresh the archive")
    p['cards'] = p.pop('red_cards') + p.pop('yellow_cards')
    p.setdefault('defensive_contribution', 0)  # rule not applicable
    return {'xp_' + k: v for k, v in p.items() if k != 'appearance'}


def snapshot(target, history):
    """Use only eligible prior rows. Target contains metadata and frozen xG, no labels."""
    out = target[KEY].copy()
    pos = target.position
    recent = history.groupby('element', sort=False).tail(5)
    for b, col in enumerate(MIN):
        pn = history.groupby('position').size()
        bn = history[history.band == b].groupby('position').size()
        prior = (pos.map(bn).fillna(0) + 1) / (pos.map(pn).fillna(0) + 3)
        n = target.element.map(recent.groupby('element').size()).fillna(0)
        hits = target.element.map(recent[recent.band == b].groupby('element').size()).fillna(0)
        out[col] = (hits + 2 * prior) / (n + 2)
    for c in PARTS:
        out[c] = 0.
    # Conditional signed points when playing each minutes band. Shrink the
    # last 12 appearances in that band towards same-season position outcomes.
    for b, col in enumerate(MIN):
        h = history[history.band == b]
        league = h.groupby('position')[PARTS].mean()
        sample = h.groupby('element', sort=False).tail(12)
        sums = sample.groupby('element')[PARTS].sum()
        n = target.element.map(sample.groupby('element').size()).fillna(0)
        for c in PARTS:
            prior = pos.map(league[c]).fillna(0.)
            rate = (target.element.map(sums[c]).fillna(0.) + 5 * prior) / (5 + n)
            out[c] += out[col] * rate
    # Scale attack/concession rates by matchup xG; shrink noisy five-match
    # estimates toward neutral. Clean-sheet chance scales as exp(-lambda).
    neutral = 1.5
    home = np.where(target.is_home == 1, 0.10, -0.10)
    attack = (target.team_xgf.fillna(neutral) + target.opp_xg_against_last5.fillna(neutral) + 2 * neutral) / 4 + home
    against = (target.team_xga.fillna(neutral) + target.opp_xg_for_last5.fillna(neutral) + 2 * neutral) / 4 - home
    for c in ['xp_goals', 'xp_assists']:
        out[c] *= attack / neutral
    out.xp_conceded *= against / neutral
    cap = pos.map({1: 4, 2: 4, 3: 1, 4: 0}) * out.p_60_plus
    out.xp_clean_sheets = np.minimum(cap, out.xp_clean_sheets * np.exp(neutral - against))
    out['component_total'] = out[PARTS].sum(axis=1) + out.p_cameo + 2 * out.p_60_plus
    return out


def load(frozen, data):
    df = pd.read_csv(frozen)
    df.cutoff = pd.to_datetime(df.cutoff, utc=True)
    rows = []
    for season in df.season.unique():
        for r in json.loads((data / 'historical' / (season + '.json')).read_text())['rows']:
            rows.append({**{k: r[k] for k in KEY}, **labels(r, season), 'minutes': r['minutes'],
                         'total_points': r['total_points'], 'kickoff': r['kickoff_time']})
    d = df.merge(pd.DataFrame(rows), on=KEY, validate='one_to_one', how='outer', indicator=True)
    if not d._merge.eq('both').all():
        raise ValueError('frozen CSV and historical cache differ')
    d['available'] = pd.to_datetime(d.kickoff, utc=True) + pd.Timedelta(hours=3)
    d['band'] = np.select([d.minutes == 0, d.minutes < 60], [0, 1], default=2)
    features = []
    for _, season in d.groupby('season'):
        season = season.sort_values(['available', 'fixture'])
        for gw, target in season.groupby('round'):
            cutoff = target.cutoff.unique()
            if len(cutoff) != 1:
                raise ValueError('inconsistent cutoff')
            prior = season[(season['round'] < gw) & (season.available < cutoff[0])]
            features.append(snapshot(target[KEY + ['position', 'is_home', 'team_xgf', 'team_xga',
                                                    'opp_xg_for_last5', 'opp_xg_against_last5']], prior))
    return d.drop(columns=PARTS).merge(pd.concat(features), on=KEY, validate='one_to_one')


def blend(train, test, cols):
    preds = []
    for package, params, threads in [(xgb, XGB_PARAMS, 'nthread'), (lgb, LGB_PARAMS, 'num_threads')]:
        params = {k: v for k, v in params.items() if k != 'n_estimators'}
        params.update({threads: 3, 'seed': 7})
        if package is xgb:
            model = xgb.train(params, xgb.DMatrix(train[cols], label=train.total_points), num_boost_round=160)
            preds.append(model.predict(xgb.DMatrix(test[cols])))
        else:
            model = lgb.train(params, lgb.Dataset(train[cols], label=train.total_points), num_boost_round=160)
            preds.append(model.predict(test[cols]))
    return np.mean(preds, axis=0)


def metrics(test, pred):
    d = test.assign(pred=pred, err=pred-test.total_points)
    # Rank by gameweek totals (not individual fixtures) for double GWs.
    gw = d.groupby(['round', 'element'], as_index=False)[['pred', 'total_points']].sum()
    top = gw.sort_values(['round', 'pred', 'element'], ascending=[True, False, True]).groupby('round').head(10)
    return dict(n=len(d), mae=d.err.abs().mean(), rmse=np.sqrt((d.err**2).mean()),
                top10=top.total_points.mean(), bias_position=d.groupby('position').err.mean().to_dict(),
                bias_minutes_band=d.groupby('band').err.mean().to_dict())


def run(df, base):
    groups = {'baseline': base, 'minutes': base + MIN, 'attack_defence': base + MIN + ATT,
              'saves_dc': base + MIN + ATT + DEF, 'full': base + MIN + PARTS}
    results = []
    winner = None
    for season, first, last, final in [('2024-25', 20, 38, False), ('2025-26', 1, 9, False),
                                       ('2025-26', 10, 19, False), ('2025-26', 20, 38, True)]:
        test = df[(df.season == season) & df['round'].between(first, last)]
        train = df[(df.available < test.cutoff.min()) & ((df.season < season) | ((df.season == season) & (df['round'] < first)))]
        if final:
            # Predeclared: lowest mean development RMSE, baseline eligible.
            winner = min(groups, key=lambda name: np.mean([r['metrics'][name]['rmse'] for r in results]))
        names = list(groups) if not final else list(dict.fromkeys(['baseline', winner]))
        m = {name: metrics(test, blend(train, test, groups[name])) for name in names}
        m['component_total'] = metrics(test, test.component_total)
        results.append(dict(season=season, first=first, last=last, final=final, metrics=m))
        print(season, first, last, [(k, round(v['rmse'], 4), round(v['top10'], 3)) for k,v in m.items()], flush=True)
    return dict(selected=winner, folds=results)


if __name__ == '__main__':
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('frozen', type=Path)
    p.add_argument('--data', type=Path, default=Path('data'))
    p.add_argument('--report', type=Path, required=True)
    a = p.parse_args()
    result = run(load(a.frozen, a.data), json.loads((a.data/'features.json').read_text())['features'])
    a.report.write_text(json.dumps(result, indent=2) + '\n')
