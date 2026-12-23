// Package config loads BoostPlugins proxy configuration from the environment.
//
// Variable names and defaults match the Python proxy (proxy.py) where they
// exist; BOOST_API_KEY, LMS_API_KEY, BOOST_TIMEOUT_SECS, BOOST_MAX_BODY_MB
// and BOOST_RATE_LIMIT_RPM are Go-side additions.
package config

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// DefaultStrategies mirrors BOOST_STRATEGIES' default in proxy.py.
const DefaultStrategies = "auto,math,code,check,cot,sc5,think"

// Config is the full runtime configuration of the proxy.
type Config struct {
	Host         string        // BOOST_HOST
	Port         int           // BOOST_PORT
	Upstream     string        // LMS_URL, no trailing slash
	Strategies   []string      // BOOST_STRATEGIES (virtual models to list)
	Parallel     int           // BOOST_PARALLEL (concurrent upstream calls per question)
	APIKey       string        // BOOST_API_KEY (optional; bearer token required from clients)
	UpstreamKey  string        // LMS_API_KEY (optional; sent to the upstream)
	Timeout      time.Duration // BOOST_TIMEOUT_SECS (per upstream request)
	MaxBodyBytes int64         // BOOST_MAX_BODY_MB
	RateLimitRPM int           // BOOST_RATE_LIMIT_RPM (per client IP; 0 = off)
}

// Addr returns the listen address.
func (c Config) Addr() string {
	return fmt.Sprintf("%s:%d", c.Host, c.Port)
}

// FromEnv builds a Config using getenv (os.Getenv in production).
func FromEnv(getenv func(string) string) (Config, error) {
	cfg := Config{
		Host:        envOr(getenv, "BOOST_HOST", "127.0.0.1"),
		Upstream:    strings.TrimRight(envOr(getenv, "LMS_URL", "http://127.0.0.1:1234"), "/"),
		APIKey:      getenv("BOOST_API_KEY"),
		UpstreamKey: getenv("LMS_API_KEY"),
	}

	var err error
	if cfg.Port, err = envInt(getenv, "BOOST_PORT", 1235); err != nil {
		return Config{}, err
	}
	if cfg.Port < 0 || cfg.Port > 65535 {
		return Config{}, fmt.Errorf("BOOST_PORT %d out of range 0-65535", cfg.Port)
	}
	if cfg.Parallel, err = envInt(getenv, "BOOST_PARALLEL", 4); err != nil {
		return Config{}, err
	}
	if cfg.Parallel < 1 {
		return Config{}, fmt.Errorf("BOOST_PARALLEL must be >= 1, got %d", cfg.Parallel)
	}
	if cfg.Parallel > 64 {
		cfg.Parallel = 64
	}

	timeoutSecs, err := envInt(getenv, "BOOST_TIMEOUT_SECS", 900)
	if err != nil {
		return Config{}, err
	}
	if timeoutSecs <= 0 {
		return Config{}, fmt.Errorf("BOOST_TIMEOUT_SECS must be > 0, got %d", timeoutSecs)
	}
	cfg.Timeout = time.Duration(timeoutSecs) * time.Second

	maxBodyMB, err := envInt(getenv, "BOOST_MAX_BODY_MB", 10)
	if err != nil {
		return Config{}, err
	}
	if maxBodyMB <= 0 {
		return Config{}, fmt.Errorf("BOOST_MAX_BODY_MB must be > 0, got %d", maxBodyMB)
	}
	cfg.MaxBodyBytes = int64(maxBodyMB) << 20

	if cfg.RateLimitRPM, err = envInt(getenv, "BOOST_RATE_LIMIT_RPM", 0); err != nil {
		return Config{}, err
	}
	if cfg.RateLimitRPM < 0 {
		return Config{}, fmt.Errorf("BOOST_RATE_LIMIT_RPM must be >= 0, got %d", cfg.RateLimitRPM)
	}

	for _, s := range strings.Split(envOr(getenv, "BOOST_STRATEGIES", DefaultStrategies), ",") {
		if s = strings.TrimSpace(s); s != "" {
			cfg.Strategies = append(cfg.Strategies, s)
		}
	}
	if len(cfg.Strategies) == 0 {
		return Config{}, fmt.Errorf("BOOST_STRATEGIES must list at least one strategy")
	}

	u, err := url.Parse(cfg.Upstream)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return Config{}, fmt.Errorf("LMS_URL %q is not a valid http(s) URL", cfg.Upstream)
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return Config{}, fmt.Errorf("LMS_URL %q must not contain a query or fragment", cfg.Upstream)
	}
	return cfg, nil
}

func envOr(getenv func(string) string, name, def string) string {
	if v := getenv(name); v != "" {
		return v
	}
	return def
}

func envInt(getenv func(string) string, name string, def int) (int, error) {
	v := getenv(name)
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil {
		return 0, fmt.Errorf("%s %q is not an integer", name, v)
	}
	return n, nil
}
