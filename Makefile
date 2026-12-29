GO ?= go
PYTHON ?= training/.venv/bin/python

.PHONY: all scrape import-historical dataset train predict site pipeline serve verify clean

all: pipeline

## Scrape raw FPL API data into data/raw
scrape:
	$(GO) run . scrape

## Cache three previous seasons from the vaastav mirror
import-historical:
	$(GO) run . import-historical -season 2023-24
	$(GO) run . import-historical -season 2024-25
	$(GO) run . import-historical -season 2025-26

## Build training dataset + prediction features
dataset:
	$(GO) run . dataset

## Train XGBoost + LightGBM (Python)
train:
	$(PYTHON) training/train.py

## Score players for the next gameweek (Go inference)
predict:
	$(GO) run . predict

## Render the static site into public/
site:
	$(GO) run . site

## Full pipeline: scrape -> dataset -> predict -> site (assumes trained models)
pipeline:
	$(GO) run . pipeline

## Check Go inference matches the native Python libraries
verify:
	$(PYTHON) training/verify.py

## Preview the site locally at http://localhost:8080
serve:
	$(PYTHON) -m http.server -d public 8080

clean:
	rm -rf data public models
