package main

import (
	"testing"

	"github.com/brandon-relentnet/nationcam/api/internal/config"
)

// Open-Meteo, for recording and for the gap fill alike, exists only with a
// commercial key: its free API is for non-commercial use only.
func TestWeatherRecorderUsesOpenMeteoOnlyWithAKey(t *testing.T) {
	job := newWeatherRecorder(&config.Config{WeatherRecorderEnabled: true}, nil, nil)
	if job.Model != nil || job.PastModel != nil {
		t.Fatal("Open-Meteo is set up without a key")
	}
	if job.StationHistory == nil || job.Fills == nil || !job.CanFill() || weatherBackfill(job) == nil {
		t.Fatal("the station gap fill is not set up")
	}
	job = newWeatherRecorder(&config.Config{WeatherRecorderEnabled: true, OpenMeteoAPIKey: "k"}, nil, nil)
	if job.Model == nil || job.PastModel == nil {
		t.Fatal("Open-Meteo is not set up with a key")
	}
	if weatherBackfill(nil) != nil {
		t.Fatal("a staff fill without a recorder")
	}
}
