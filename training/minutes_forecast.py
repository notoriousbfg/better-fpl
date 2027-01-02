"""Offline minutes-band forecasts. No changes to production features or models."""
import argparse
import csv
import json
from collections import Counter, defaultdict, deque
from datetime import datetime, timedelta
from itertools import groupby
from pathlib import Path


BANDS = ('p_zero', 'p_cameo', 'p_60_plus')


def forecasts(rows):
    """One season per call: element ids and position priors are season-local."""
    history = defaultdict(lambda: deque(maxlen=5))
    counts = defaultdict(Counter)
    pending = []
    last_cutoff = None
    for gw, group in groupby(sorted(rows, key=lambda r: r['round']), key=lambda r: r['round']):
        group = list(group)
        # Archive has kickoffs, not deadline snapshots. Use a conservative buffer;
        # hold out the entire target round, including earlier double-GW fixtures.
        cutoff = min(datetime.fromisoformat(r['kickoff_time'].replace('Z', '+00:00')) for r in group) - timedelta(days=1)
        if last_cutoff is not None and cutoff < last_cutoff:
            raise ValueError(f'GW{gw}: nonchronological cutoff; supply real deadlines before evaluating')
        last_cutoff = cutoff
        later = []
        for kickoff, elem, pos, band in sorted(pending):
            if kickoff < cutoff:
                history[elem].append(band)
                counts[pos][band] += 1
            else:
                later.append((kickoff, elem, pos, band))
        pending = later
        for r in group:
            elem, pos = r['element'], r['position']
            prior = [(counts[pos][b] + 1) / (sum(counts[pos].values()) + 3) for b in range(3)]
            recent = history[elem]
            prob = [(recent.count(b) + 2 * prior[b]) / (len(recent) + 2) for b in range(3)]
            band = 0 if r['minutes'] == 0 else 1 if r['minutes'] < 60 else 2
            yield r, prob, prior, band
            pending.append((datetime.fromisoformat(r['kickoff_time'].replace('Z', '+00:00')), elem, pos, band))


def run(path, writer):
    data = json.loads(path.read_text())
    scores = [0., 0.]
    n = 0
    for row, prob, prior, band in forecasts(data['rows']):
        if writer:
            writer.writerow([data['season'], row['round'], row['element'], row['fixture'], *prob])
        for i, p in enumerate((prob, prior)):
            scores[i] += sum((v - int(b == band)) ** 2 for b, v in enumerate(p))
        n += 1
    print(f"{data['season']} ({n} player-fixtures): multiclass Brier, lower is better: "
          f"recent+position {scores[0]/n:.4f}, position alone {scores[1]/n:.4f}")


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('cache', type=Path, nargs='+')
    parser.add_argument('--csv', type=argparse.FileType('w'), help='optional offline feature export')
    args = parser.parse_args()
    writer = csv.writer(args.csv) if args.csv else None
    if writer:
        writer.writerow(['season', 'round', 'element', 'fixture', *BANDS])
    for path in args.cache:
        run(path, writer)
