// Command better-fpl scrapes the FPL API, builds ML datasets from raw player
// data, runs XGBoost/LightGBM inference and generates a static prediction
// site for GitHub Pages.
//
// Usage:
//
//	better-fpl scrape              # download raw API data into data/raw
//	better-fpl import-historical   # cache a previous season from vaastav
//	better-fpl dataset             # build data/train.csv + data/predict.json
//	better-fpl predict             # score players -> data/predictions.json
//	better-fpl site                # render the static site -> public/
//	better-fpl pipeline            # all of the above
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"better-fpl/internal/bonus"
	"better-fpl/internal/dataset"
	"better-fpl/internal/fpl"
	"better-fpl/internal/historical"
	"better-fpl/internal/predict"
	"better-fpl/internal/site"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	cmd := os.Args[1]
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	dataDir := fs.String("data", "data", "directory for scraped data and datasets")
	modelsDir := fs.String("models", "models", "directory containing trained models")
	outDir := fs.String("out", "public", "output directory for the static site")
	season := fs.String("season", "2025-26", "historical season to import")
	if err := fs.Parse(os.Args[2:]); err != nil {
		os.Exit(2)
	}

	var err error
	switch cmd {
	case "snapshot":
		var path string
		path, err = fpl.NewClient().Capture(*dataDir)
		if err == nil {
			fmt.Println(path)
		}
	case "scrape":
		err = runScrape(*dataDir)
	case "import-historical":
		err = runImportHistorical(*dataDir, *season)
	case "dataset":
		_, err = runDataset(*dataDir)
	case "predict":
		_, err = runPredict(*dataDir, *modelsDir)
	case "site":
		err = runSite(*dataDir, *outDir)
	case "pipeline":
		err = runScrape(*dataDir)
		if err == nil {
			_, err = runDataset(*dataDir)
		}
		if err == nil {
			_, err = runPredict(*dataDir, *modelsDir)
		}
		if err == nil {
			err = runSite(*dataDir, *outDir)
		}
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: better-fpl <snapshot|scrape|import-historical|dataset|predict|site|pipeline> [flags]")
}

func runScrape(dataDir string) error {
	return fpl.NewClient().Scrape(dataDir)
}

func runImportHistorical(dataDir, season string) error {
	return historical.Import(season, dataDir)
}

func runDataset(dataDir string) (*dataset.PredictInput, error) {
	bs, fixtures, summaries, err := fpl.Load(dataDir)
	if err != nil {
		return nil, err
	}
	return dataset.Build(bs, fixtures, summaries, dataDir)
}

func runPredict(dataDir, modelsDir string) (*predict.Output, error) {
	return predict.Run(dataDir, modelsDir)
}

func runSite(dataDir, outDir string) error {
	body, err := os.ReadFile(dataDir + "/predictions.json")
	if err != nil {
		return fmt.Errorf("reading predictions.json (run the predict command first): %w", err)
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(body, &payload); err != nil {
		return err
	}
	var gw struct {
		ID       int       `json:"id"`
		Deadline time.Time `json:"deadline"`
	}
	if err := json.Unmarshal(payload["gameweek"], &gw); err != nil {
		return err
	}
	reports, err := fpl.LoadReports(dataDir, gw.ID, gw.Deadline)
	if err != nil {
		return err
	}
	payload["fpl_reports"], err = json.Marshal(reports)
	if err != nil {
		return err
	}
	// The experimental view is optional; a predictions-only checkout can still build the site.
	delete(payload, "bonus_forecasts")
	var generatedAt time.Time
	var players []bonus.SitePlayer
	if json.Unmarshal(payload["generated_at"], &generatedAt) == nil && json.Unmarshal(payload["players"], &players) == nil {
		forecasts, err := bonus.ForecastSite(dataDir, gw.ID, gw.Deadline, generatedAt, players)
		switch {
		case err != nil && !errors.Is(err, os.ErrNotExist):
			fmt.Fprintf(os.Stderr, "site: experimental bonus unavailable: %v\n", err)
		case len(forecasts) > 0:
			payload["bonus_forecasts"], err = json.Marshal(forecasts)
			if err != nil {
				return err
			}
		}
	}
	body, err = json.Marshal(payload)
	if err != nil {
		return err
	}
	return site.Generate(outDir, body)
}
