package config

import (
	"flag"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Config contains runtime configuration parameters for telego-bot-api.
type Config struct {
	AppID         int
	AppHash       string
	HTTPAddr      string
	OutboundIPs   []string
	RedisAddr     string
	RedisPassword string
	RedisDB       int
	LogLevel      string
	LogFormat     string
	// LogSampleFirst and LogSampleThereafter sample per-event log lines per bot: the
	// first LogSampleFirst lines of a bot in a second, then every LogSampleThereafter-th
	// (<= 1 logs everything).
	LogSampleFirst      int
	LogSampleThereafter int
	MTProtoDebug        bool
	// TraceBots lists bots traced in full at info level: Bot API requests with parameters and
	// responses, MTProto requests and updates, /file/ downloads and the MTProto connection lifecycle.
	TraceBots        []int64
	PprofAddr        string
	WarmupAll        bool
	HTTPReadTimeout  time.Duration
	HTTPWriteTimeout time.Duration
	HTTPIdleTimeout  time.Duration
	// PublicStatus exposes /health, /status and /metrics to public IPs.
	// By default they answer only loopback and private-network clients.
	PublicStatus bool
	// StallDumpDir receives goroutine dumps taken automatically when a request or the
	// update queue stalls. Empty disables dumps.
	StallDumpDir string
}

// Load loads configuration from environment variables and command-line flags.
func Load() *Config {
	cfg := &Config{
		AppID:               2040,
		AppHash:             "b18441a1ff607e10a989891a5462e627",
		HTTPAddr:            "127.0.0.1:8081",
		StallDumpDir:        filepath.Join(os.TempDir(), "telego-stalls"),
		OutboundIPs:         nil,
		RedisAddr:           "127.0.0.1:6379",
		RedisPassword:       "",
		RedisDB:             0,
		LogLevel:            "info",
		LogFormat:           "console",
		LogSampleFirst:      5,
		LogSampleThereafter: 100,
		MTProtoDebug:        false,
		HTTPReadTimeout:     30 * time.Minute,  // generous enough for 2GB uploads on slow links, but bounds stuck clients
		HTTPWriteTimeout:    600 * time.Second, // 10 minutes to allow multi-part MTProto uploads and downloads
		HTTPIdleTimeout:     60 * time.Second,  // keep-alive idle connection timeout
	}

	if val := getEnv("TELEGO_API_ID", "TELEGRAM_API_ID", "API_ID"); val != "" {
		if id, err := strconv.Atoi(val); err == nil {
			cfg.AppID = id
		}
	}
	if val := getEnv("TELEGO_API_HASH", "TELEGRAM_API_HASH", "API_HASH"); val != "" {
		cfg.AppHash = val
	}
	if val := getEnv("TELEGO_HTTP_ADDR", "HTTP_ADDR"); val != "" {
		cfg.HTTPAddr = val
	}
	if val := getEnv("TELEGO_OUTBOUND_IPS", "OUTBOUND_IPS"); val != "" {
		cfg.OutboundIPs = strings.Split(val, ",")
	}
	if val := getEnv("TELEGO_REDIS_ADDR", "REDIS_ADDR"); val != "" {
		cfg.RedisAddr = val
	}
	if val := getEnv("TELEGO_REDIS_PASSWORD", "TELEGO_REDIS_PASS", "REDIS_PASSWORD", "REDIS_PASS"); val != "" {
		cfg.RedisPassword = val
	}
	if val := getEnv("TELEGO_REDIS_DB", "REDIS_DB"); val != "" {
		if db, err := strconv.Atoi(val); err == nil {
			cfg.RedisDB = db
		}
	}
	if val := getEnv("TELEGO_LOG_LEVEL", "LOG_LEVEL"); val != "" {
		cfg.LogLevel = val
	}
	if val := getEnv("TELEGO_LOG_FORMAT", "LOG_FORMAT"); val != "" {
		cfg.LogFormat = val
	}
	if val := getEnv("TELEGO_LOG_SAMPLE_FIRST", "LOG_SAMPLE_FIRST"); val != "" {
		if n, err := strconv.Atoi(val); err == nil {
			cfg.LogSampleFirst = n
		}
	}
	if val := getEnv("TELEGO_LOG_SAMPLE_THEREAFTER", "LOG_SAMPLE_THEREAFTER"); val != "" {
		if n, err := strconv.Atoi(val); err == nil {
			cfg.LogSampleThereafter = n
		}
	}
	if val := getEnv("TELEGO_MTPROTO_DEBUG", "MTPROTO_DEBUG"); val == "true" || val == "1" {
		cfg.MTProtoDebug = true
	}
	if val := getEnv("TELEGO_TRACE_BOTS", "TRACE_BOTS"); val != "" {
		cfg.TraceBots = parseBotIDs(val)
	}
	if val := getEnv("TELEGO_PPROF_ADDR", "PPROF_ADDR"); val != "" {
		cfg.PprofAddr = val
	}
	if val, ok := os.LookupEnv("TELEGO_STALL_DUMP_DIR"); ok {
		cfg.StallDumpDir = val
	}
	if val := getEnv("TELEGO_PUBLIC_STATUS", "PUBLIC_STATUS"); val == "true" || val == "1" {
		cfg.PublicStatus = true
	}
	if val := getEnv("TELEGO_WARMUP_ALL", "WARMUP_ALL"); val == "true" || val == "1" {
		cfg.WarmupAll = true
	}
	if val := getEnv("TELEGO_HTTP_READ_TIMEOUT", "HTTP_READ_TIMEOUT"); val != "" {
		if d, err := time.ParseDuration(val); err == nil {
			cfg.HTTPReadTimeout = d
		} else if s, err := strconv.Atoi(val); err == nil {
			cfg.HTTPReadTimeout = time.Duration(s) * time.Second
		}
	}
	if val := getEnv("TELEGO_HTTP_WRITE_TIMEOUT", "HTTP_WRITE_TIMEOUT"); val != "" {
		if d, err := time.ParseDuration(val); err == nil {
			cfg.HTTPWriteTimeout = d
		} else if s, err := strconv.Atoi(val); err == nil {
			cfg.HTTPWriteTimeout = time.Duration(s) * time.Second
		}
	}
	if val := getEnv("TELEGO_HTTP_IDLE_TIMEOUT", "HTTP_IDLE_TIMEOUT"); val != "" {
		if d, err := time.ParseDuration(val); err == nil {
			cfg.HTTPIdleTimeout = d
		} else if s, err := strconv.Atoi(val); err == nil {
			cfg.HTTPIdleTimeout = time.Duration(s) * time.Second
		}
	}

	var ipsFlag, traceBotsFlag string
	var readTimeoutFlag, writeTimeoutFlag, idleTimeoutFlag string
	flag.IntVar(&cfg.AppID, "api-id", cfg.AppID, "Telegram API ID (from my.telegram.org)")
	flag.StringVar(&cfg.AppHash, "api-hash", cfg.AppHash, "Telegram API Hash")
	flag.StringVar(&cfg.HTTPAddr, "http-addr", cfg.HTTPAddr, "HTTP listen address")
	flag.StringVar(&ipsFlag, "outbound-ips", "", "Comma-separated list of local outbound IPs for MTProto connections")
	flag.StringVar(&cfg.RedisAddr, "redis-addr", cfg.RedisAddr, "Redis server address (e.g. 127.0.0.1:6379)")
	flag.StringVar(&cfg.RedisPassword, "redis-pass", cfg.RedisPassword, "Redis server password")
	flag.IntVar(&cfg.RedisDB, "redis-db", cfg.RedisDB, "Redis database number")
	flag.StringVar(&cfg.LogLevel, "log-level", cfg.LogLevel, "Log level: debug, info, warn, error")
	flag.StringVar(&cfg.LogFormat, "log-format", cfg.LogFormat, "Log format: console (human-readable colors) or json (production)")
	flag.IntVar(&cfg.LogSampleFirst, "log-sample-first", cfg.LogSampleFirst, "Per-event log lines (updates, webhook deliveries, API requests) written in full per bot per second")
	flag.IntVar(&cfg.LogSampleThereafter, "log-sample-thereafter", cfg.LogSampleThereafter, "After log-sample-first, write every Nth per-event line of a bot (<= 1 disables sampling)")
	flag.BoolVar(&cfg.MTProtoDebug, "mtproto-debug", cfg.MTProtoDebug, "Enable verbose wire-level MTProto transport debug dumps (default: false)")
	flag.StringVar(&traceBotsFlag, "trace-bots", "", "Comma-separated bot IDs traced in full at info level: every Bot API request with parameters and response, every MTProto request and update, /file/ downloads, the MTProto connection lifecycle (user content is masked)")
	flag.StringVar(&cfg.StallDumpDir, "stall-dump-dir", cfg.StallDumpDir, "Directory for automatic goroutine dumps on stalls (empty disables)")
	flag.StringVar(&cfg.PprofAddr, "pprof-addr", cfg.PprofAddr, "Optional address for pprof HTTP server (e.g. 127.0.0.1:6060)")
	flag.BoolVar(&cfg.WarmupAll, "warmup-all", cfg.WarmupAll, "Warm up all registered bots in background (default: false, lazy on-demand like official telegram-bot-api)")
	flag.BoolVar(&cfg.PublicStatus, "public-status", cfg.PublicStatus, "Serve /health, /status and /metrics to public IPs (default: loopback and private networks only)")
	flag.StringVar(&readTimeoutFlag, "http-read-timeout", "", "HTTP read timeout (e.g. 0, 300s, 10m; default: 30m)")
	flag.StringVar(&writeTimeoutFlag, "http-write-timeout", "", "HTTP write timeout (e.g. 300s, 10m; default: 600s)")
	flag.StringVar(&idleTimeoutFlag, "http-idle-timeout", "", "HTTP idle timeout (e.g. 60s, 2m; default: 60s)")
	flag.Parse()

	if traceBotsFlag != "" {
		cfg.TraceBots = parseBotIDs(traceBotsFlag)
	}
	if ipsFlag != "" {
		cfg.OutboundIPs = strings.Split(ipsFlag, ",")
	}
	if readTimeoutFlag != "" {
		if d, err := time.ParseDuration(readTimeoutFlag); err == nil {
			cfg.HTTPReadTimeout = d
		} else if s, err := strconv.Atoi(readTimeoutFlag); err == nil {
			cfg.HTTPReadTimeout = time.Duration(s) * time.Second
		}
	}
	if writeTimeoutFlag != "" {
		if d, err := time.ParseDuration(writeTimeoutFlag); err == nil {
			cfg.HTTPWriteTimeout = d
		} else if s, err := strconv.Atoi(writeTimeoutFlag); err == nil {
			cfg.HTTPWriteTimeout = time.Duration(s) * time.Second
		}
	}
	if idleTimeoutFlag != "" {
		if d, err := time.ParseDuration(idleTimeoutFlag); err == nil {
			cfg.HTTPIdleTimeout = d
		} else if s, err := strconv.Atoi(idleTimeoutFlag); err == nil {
			cfg.HTTPIdleTimeout = time.Duration(s) * time.Second
		}
	}

	return cfg
}

func getEnv(keys ...string) string {
	for _, k := range keys {
		if v := os.Getenv(k); v != "" {
			return v
		}
	}
	return ""
}

// parseBotIDs parses a comma-separated list of bot IDs, ignoring entries that are not numbers.
func parseBotIDs(list string) []int64 {
	var ids []int64
	for _, part := range strings.Split(list, ",") {
		if id, err := strconv.ParseInt(strings.TrimSpace(part), 10, 64); err == nil {
			ids = append(ids, id)
		}
	}
	return ids
}
