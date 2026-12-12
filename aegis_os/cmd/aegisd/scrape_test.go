package main

import "testing"

func TestClaimScrapeOneAtATimeAndCancel(t *testing.T) {
	ctx := claimScrape()
	if ctx == nil {
		t.Fatal("first claim failed")
	}
	if claimScrape() != nil {
		t.Fatal("second claim should be refused while one runs")
	}
	cancelScrape()
	if ctx.Err() == nil {
		t.Fatal("cancel did not cancel the context")
	}
	scrapeTracker.mu.Lock()
	scrapeTracker.state.Scraping = false
	scrapeTracker.mu.Unlock()
}
