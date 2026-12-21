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

func TestLoadCacheAndRedisConfig(t *testing.T) {
	t.Run("defaults when unset", func(t *testing.T) {
		t.Setenv("MEOWPAN_REDIS_URL", "")
		t.Setenv("MEOWPAN_REDIS_PREFIX", "")
		t.Setenv("MEOWPAN_CACHE_L1_BYTES", "")
		cfg := Load()
		if cfg.RedisURL != "" {
			t.Fatalf("RedisURL = %q, want empty", cfg.RedisURL)
		}
		if cfg.RedisPrefix != "mp:" {
			t.Fatalf("RedisPrefix = %q, want mp:", cfg.RedisPrefix)
		}
		if cfg.CacheL1MaxBytes != 64<<20 {
			t.Fatalf("CacheL1MaxBytes = %d, want %d", cfg.CacheL1MaxBytes, 64<<20)
		}
	})

	t.Run("explicit redis url schemes and prefix", func(t *testing.T) {
		urls := []string{
			"redis://:secret@127.0.0.1:6379/2",
			"rediss://user:pass@redis.example.com:6380/0",
			"unix:///var/run/redis/redis.sock?db=1",
		}
		for _, u := range urls {
			t.Setenv("MEOWPAN_REDIS_URL", "  "+u+"  ")
			t.Setenv("MEOWPAN_REDIS_PREFIX", "  custom:  ")
			t.Setenv("MEOWPAN_CACHE_L1_BYTES", "16777216")
			cfg := Load()
			if cfg.RedisURL != u {
				t.Fatalf("RedisURL = %q, want %q", cfg.RedisURL, u)
			}
			if cfg.RedisPrefix != "custom:" {
				t.Fatalf("RedisPrefix = %q, want custom:", cfg.RedisPrefix)
			}
			if cfg.CacheL1MaxBytes != 16<<20 {
				t.Fatalf("CacheL1MaxBytes = %d, want %d", cfg.CacheL1MaxBytes, 16<<20)
			}
		}
	})

	t.Run("invalid or negative cache bytes falls back to default, zero allowed", func(t *testing.T) {
		t.Setenv("MEOWPAN_CACHE_L1_BYTES", "not-a-number")
		if got := Load().CacheL1MaxBytes; got != 64<<20 {
			t.Fatalf("invalid bytes = %d, want %d", got, 64<<20)
		}
		t.Setenv("MEOWPAN_CACHE_L1_BYTES", "-1024")
		if got := Load().CacheL1MaxBytes; got != 64<<20 {
			t.Fatalf("negative bytes = %d, want %d", got, 64<<20)
		}
		t.Setenv("MEOWPAN_CACHE_L1_BYTES", "0")
		if got := Load().CacheL1MaxBytes; got != 0 {
			t.Fatalf("zero bytes = %d, want 0", got)
		}
	})
}
