package config

import "testing"

func TestLoadDefaultParallelParts(t *testing.T) {
	cases := []struct {
		name string
		env  string
		want int
	}{
		{name: "unset defaults to 10", env: "", want: 10},
		{name: "valid value", env: "16", want: 16},
		{name: "lower bound", env: "1", want: 1},
		{name: "upper bound", env: "32", want: 32},
		{name: "zero clamped to 1", env: "0", want: 1},
		{name: "negative clamped to 1", env: "-8", want: 1},
		{name: "above 32 clamped to 32", env: "64", want: 32},
		{name: "non-numeric falls back to 10", env: "fast", want: 10},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("MEOWPAN_DEFAULT_PARALLEL_PARTS", tc.env)
			cfg := Load()
			if cfg.DefaultParallelParts != tc.want {
				t.Fatalf("DefaultParallelParts = %d, want %d", cfg.DefaultParallelParts, tc.want)
			}
		})
	}
}

func TestLoadFFmpegPath(t *testing.T) {
	t.Run("default when unset", func(t *testing.T) {
		t.Setenv("MEOWPAN_FFMPEG_PATH", "")
		cfg := Load()
		if cfg.FFmpegPath != "ffmpeg" {
			t.Fatalf("FFmpegPath = %q, want ffmpeg", cfg.FFmpegPath)
		}
	})
	t.Run("explicit override trimmed", func(t *testing.T) {
		t.Setenv("MEOWPAN_FFMPEG_PATH", "  /usr/local/bin/ffmpeg  ")
		cfg := Load()
		if cfg.FFmpegPath != "/usr/local/bin/ffmpeg" {
			t.Fatalf("FFmpegPath = %q, want /usr/local/bin/ffmpeg", cfg.FFmpegPath)
		}
	})
}
