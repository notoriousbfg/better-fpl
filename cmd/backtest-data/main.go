// Export frozen historical baseline features to stdout for the offline experiment.
package main

import (
	"better-fpl/internal/dataset"
	"better-fpl/internal/historical"
	"encoding/json"
	"flag"
	"log"
	"os"
	"time"
)

func main() {
	dir := flag.String("data", "data", "data root with historical caches")
	file := flag.String("deadlines", "", "optional JSON: {season: {round: RFC3339 deadline}}")
	flag.Parse()
	d := map[string]map[int]time.Time{}
	if *file != "" {
		b, e := os.ReadFile(*file)
		if e != nil {
			log.Fatal(e)
		}
		if e = json.Unmarshal(b, &d); e != nil {
			log.Fatal(e)
		}
	}
	seasons, e := historical.Load(*dir)
	if e != nil {
		log.Fatal(e)
	}
	if len(seasons) == 0 {
		log.Fatal("no historical seasons")
	}
	if e = dataset.ExportExperiment(os.Stdout, seasons, d); e != nil {
		log.Fatal(e)
	}
}
