# Experimental fixture-level bonus simulation

This experiment forecasts the probability of **0, 1, 2, or 3 FPL bonus points** for each player-fixture. The site's **Bonus probabilities · Experimental** view shares the points view's filters but does not change production forecasts or rankings.

## Run it

With the 2023–24 through 2025–26 historical caches already available locally:

```sh
go test ./internal/bonus
go run ./cmd/bonus-experiment -draws 512 -seed 7 \
  -forecasts /tmp/fpl-bonus-forecasts.csv > /tmp/fpl-bonus-report.json
```

The JSON report compares expected bonus against the current standalone component bonus formula. The optional CSV contains each probability, expected bonus, appearance probability, expected minutes, mean BPS conditional on appearing, baseline bonus, and observed labels for auditing. It is **historical backtest output**, not an upcoming-gameweek feed. Supply `-deadlines path.json` with `{ "2025-26": { "1": "<RFC3339 timestamp>" } }` to override the deadline proxies. `-data` selects the root containing `historical/`, and `-seasons` selects the evaluation seasons.

## Website view

`make site` uses the same simulator to build optional bonus distributions from local `data/raw/` for the target gameweek in `predictions.json`. The roster and fixture labels come from that prediction file, and matchups must agree with the raw fixture cache. It uses only current-season matches from earlier gameweeks, marked complete in the cache and with kickoff plus three hours before the prediction timestamp. It does not retrieve injury news, rebuild the points models, or regenerate `predictions.json`. Without matching raw data or usable completed history, the site can still build, but bonus forecasts are unavailable. Double gameweeks have a separate row per fixture; zero bonus includes non-appearances. Percentages are Monte Carlo estimates from 512 draws per fixture.

## How it works

1. Freeze form at the gameweek deadline on both legs of a double. Use only earlier rounds with kickoff plus three hours strictly before the cutoff. Without a supplied deadline, use the earliest recorded kickoff of the gameweek minus 24 hours.
2. Estimate minutes-band odds from up to five prior fixtures and a position prior. Draw a recent team participation pattern, then sample one keeper and groups of longer appearances (60+ minutes) and cameos without replacement from each side. The draws are participation scenarios, not literal starting lineups or substitutions.
3. For each selected player, draw minutes and integer BPS together from a mixture of up to 12 personal outcomes in that band and the league position/band pool, with a weight of five for the pooled prior. Use the previous season's pool and team patterns as a fallback when current data is unavailable; don't transfer player IDs between seasons.
4. Rank all simulated participants in the fixture for 3/2/1 bonus, using competition ranks for ties (e.g. 3/3/1 or 3/2/2). Average across draws. The component baseline instead averages prior bonus awards by minutes band and position, independently for each player.

## Results and limitations

Seeds and settings as shown above: 2024–25 and 2025–26, **760 fixtures**, **57,030 player-fixtures**, of which **23,058** played. All 76 deadline cutoffs were proxies. Applying the bonus award rule to the archived minutes and BPS reproduced all recorded bonus awards in this sample. That checks the scoring code, not the quality of the forecasts.

| Evaluation rows | Simulation MAE | Component MAE | Simulation RMSE | Component RMSE |
| --- | ---: | ---: | ---: | ---: |
| All players | 0.1488 | 0.1497 | 0.4211 | 0.4222 |
| Players who actually appeared | 0.3194 | 0.3127 | 0.6576 | 0.6592 |

The gains are small and mixed: MAE worsens among actual participants, while RMSE improves slightly in both samples. This is not evidence that replacing the component forecast will improve gameweek rankings or total points. The baseline and simulation also handle cold starts differently, so this comparison does not isolate the effect of joint ranking.

The backtest takes player membership, position, and fixture schedule from the historical cache, not verified pre-deadline snapshots. The archived pool may therefore differ from what was knowable at the time. Conditional BPS draws are otherwise independent across players: they don't share a simulated result, goals, clean sheets, or match events. The participation heuristic approximates counts rather than enforcing a full lineup, substitutions, or team-minute budget, and prior-season fallback pools may span BPS rule changes. Before relying on it for rankings, validate it prospectively using dated squad information and compare variants using the same minutes forecasts.
