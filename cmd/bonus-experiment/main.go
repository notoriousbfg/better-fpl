// Command bonus-experiment evaluates fixture-level bonus forecasts on local caches.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"strings"
	"time"

	"better-fpl/internal/bonus"
	"better-fpl/internal/historical"
)

func main() {
	data := flag.String("data", "data", "existing data root containing historical season caches")
	seasons := flag.String("seasons", "2024-25,2025-26", "comma-separated evaluation seasons")
	cutoffs := flag.String("deadlines", "", "optional JSON map: season -> gameweek -> RFC3339 deadline")
	forecastPath := flag.String("forecasts", "", "optional output path for per-player-fixture CSV")
	seed := flag.Int64("seed", 7, "deterministic base seed")
	draws := flag.Int("draws", 512, "Monte Carlo draws per fixture")
	flag.Parse()
	list := strings.Split(*seasons, ",")
	for i, s := range list {
		list[i] = strings.TrimSpace(s)
		if list[i] == "" {
			log.Fatal("provide at least one valid evaluation season")
		}
	}
	var deadlines map[string]map[int]time.Time
	if *cutoffs != "" {
		b, err := os.ReadFile(*cutoffs)
		if err != nil {
			log.Fatal(err)
		}
		if err := json.Unmarshal(b, &deadlines); err != nil {
			log.Fatal(err)
		}
	}
	cache, err := historical.Load(*data)
	if err != nil {
		log.Fatal(err)
	}
	var file *os.File
	var writer io.Writer
	if *forecastPath != "" {
		// Do not overwrite an existing forecast or input cache.
		file, err = os.OpenFile(*forecastPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			log.Fatal(err)
		}
		writer = file
	}
	body, err := bonus.Backtest(cache, list, deadlines, *seed, *draws, writer)
	if file != nil {
		if closeErr := file.Close(); err == nil {
			err = closeErr
		}
	}
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(string(body))
}
