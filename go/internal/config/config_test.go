package config

import (
	"testing"
	"time"
)

func envOf(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestDefaults(t *testing.T) {
	cfg, err := FromEnv(envOf(nil))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Host != "127.0.0.1" || cfg.Port != 1235 || cfg.Upstream != "http://127.0.0.1:1234" {
		t.Fatalf("cfg=%+v", cfg)
	}
	if cfg.Parallel != 4 || cfg.Timeout != 900*time.Second || cfg.MaxBodyBytes != 10<<20 || cfg.RateLimitRPM != 0 {
		t.Fatalf("cfg=%+v", cfg)
	}
	want := []string{"auto", "math", "code", "check", "cot", "sc5", "think"}
	if len(cfg.Strategies) != len(want) {
		t.Fatalf("strategies=%v", cfg.Strategies)
	}
	for i, s := range want {
		if cfg.Strategies[i] != s {
			t.Fatalf("strategies=%v", cfg.Strategies)
		}
	}
}

func TestOverrides(t *testing.T) {
	cfg, err := FromEnv(envOf(map[string]string{
		"BOOST_HOST": "0.0.0.0", "BOOST_PORT": "8080",
		"LMS_URL": "https://example.com:9999/", "BOOST_STRATEGIES": "cot, sc3 ,think",
		"BOOST_PARALLEL": "8", "BOOST_API_KEY": "k1", "LMS_API_KEY": "k2",
		"BOOST_TIMEOUT_SECS": "60", "BOOST_MAX_BODY_MB": "2", "BOOST_RATE_LIMIT_RPM": "120",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Addr() != "0.0.0.0:8080" || cfg.Upstream != "https://example.com:9999" {
		t.Fatalf("cfg=%+v", cfg)
	}
	if cfg.APIKey != "k1" || cfg.UpstreamKey != "k2" || cfg.Timeout != time.Minute ||
		cfg.MaxBodyBytes != 2<<20 || cfg.RateLimitRPM != 120 || cfg.Parallel != 8 {
		t.Fatalf("cfg=%+v", cfg)
	}
	if len(cfg.Strategies) != 3 || cfg.Strategies[1] != "sc3" {
		t.Fatalf("strategies=%v", cfg.Strategies)
	}
}

func TestInvalid(t *testing.T) {
	for name, env := range map[string]map[string]string{
		"port not int":     {"BOOST_PORT": "abc"},
		"port range":       {"BOOST_PORT": "70000"},
		"parallel zero":    {"BOOST_PARALLEL": "0"},
		"timeout zero":     {"BOOST_TIMEOUT_SECS": "0"},
		"max body zero":    {"BOOST_MAX_BODY_MB": "0"},
		"rate negative":    {"BOOST_RATE_LIMIT_RPM": "-1"},
		"strategies empty": {"BOOST_STRATEGIES": " , "},
		"upstream scheme":  {"LMS_URL": "ftp://example.com"},
		"upstream query":   {"LMS_URL": "http://example.com/?x=1"},
	} {
		if _, err := FromEnv(envOf(env)); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}
