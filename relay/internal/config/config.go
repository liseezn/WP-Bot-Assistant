// Package config 负责 Relay 的环境变量配置加载与启动期校验。
//
// 约定（见 docs/config-reference.md 第 2.3、2.5、3 节）：
//   - 只从环境变量读取，不读配置文件，不做静默降级；
//   - 缺失必填项、枚举不命中白名单、数值越界、布尔非法都视为非法配置，启动即退出；
//   - 错误信息只包含变量名与失败原因，绝不包含变量值（避免把值写进日志）。
package config

import (
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
)

// 白名单取值（docs/config-reference.md 第 3.1、3.2、3.8 节）。
const (
	EnvDev  = "dev"
	EnvTest = "test"
	EnvProd = "prod"

	LogLevelDebug = "debug"
	LogLevelInfo  = "info"
	LogLevelWarn  = "warn"
	LogLevelError = "error"

	LogFormatJSON = "json"
	LogFormatText = "text"
)

// 默认值与取值范围（docs/config-reference.md 第 3.2、3.8 节）。
const (
	defaultLogLevel        = LogLevelInfo
	defaultLogFormat       = LogFormatJSON
	defaultHTTPListenAddr  = "127.0.0.1:8080"
	defaultDBBusyTimeoutMS = 5000

	// MinDBBusyTimeoutMS / MaxDBBusyTimeoutMS 是 DB_BUSY_TIMEOUT_MS 的合法闭区间。
	MinDBBusyTimeoutMS = 1
	MaxDBBusyTimeoutMS = 60000
)

// 环境变量名（与 docs/config-reference.md 及根目录 .env.example 保持一致）。
const (
	envAppEnv         = "APP_ENV"
	envLogLevel       = "LOG_LEVEL"
	envLogFormat      = "LOG_FORMAT"
	envHTTPListenAddr = "HTTP_LISTEN_ADDR"
	envDatabasePath   = "DATABASE_PATH"
	envDBBusyTimeout  = "DB_BUSY_TIMEOUT_MS"
	envDBWALEnabled   = "DB_WAL_ENABLED"
	envMetricsEnabled = "METRICS_ENABLED"
)

// ErrInvalid 是配置非法的哨兵错误，调用方可用 errors.Is 判定。
var ErrInvalid = errors.New("invalid configuration")

// Config 是 Relay 的启动配置。
//
// 本骨架只包含 Phase 2 底座需要的字段；凭据类配置（ENCRYPTION_KEY、AI_API_KEY、
// ILINK_* 等）在后续阶段接入，且一律不得出现在本结构体的日志输出中。
type Config struct {
	AppEnv          string
	LogLevel        string
	LogFormat       string
	HTTPListenAddr  string
	DatabasePath    string
	DBBusyTimeoutMS int
	DBWALEnabled    bool
	MetricsEnabled  bool
}

// Problem 描述一个配置校验失败项：只有变量名与失败原因，不含变量值。
type Problem struct {
	Variable string
	Reason   string
}

// ValidationError 汇总启动期发现的全部配置问题（一次报全，避免反复重启试错）。
type ValidationError struct {
	Problems []Problem
}

// Error 实现 error。输出中只有变量名与原因，不含任何取值。
func (e *ValidationError) Error() string {
	parts := make([]string, 0, len(e.Problems))
	for _, p := range e.Problems {
		parts = append(parts, p.Variable+": "+p.Reason)
	}
	return ErrInvalid.Error() + ": " + strings.Join(parts, "; ")
}

// Unwrap 让 errors.Is(err, ErrInvalid) 成立。
func (e *ValidationError) Unwrap() error { return ErrInvalid }

type problems []Problem

func (p *problems) add(variable, reason string) {
	*p = append(*p, Problem{Variable: variable, Reason: reason})
}

func (p problems) err() error {
	if len(p) == 0 {
		return nil
	}
	return &ValidationError{Problems: p}
}

// Load 读取并校验配置。
//
// getenv 与 os.Getenv 语义一致：无法区分「未设置」与「显式空字符串」，两者都按
// 未设置处理。必填项因此报错；可选项回落到默认值（docs/config-reference.md 2.5）。
// 不做 trim 或大小写模糊匹配（布尔值除外，见 parseBoolSetting）。
func Load(getenv func(string) string) (*Config, error) {
	if getenv == nil {
		return nil, errors.New("config: getenv must not be nil")
	}

	var found problems
	cfg := &Config{
		AppEnv:         getenv(envAppEnv),
		LogLevel:       valueOrDefault(getenv(envLogLevel), defaultLogLevel),
		LogFormat:      valueOrDefault(getenv(envLogFormat), defaultLogFormat),
		HTTPListenAddr: valueOrDefault(getenv(envHTTPListenAddr), defaultHTTPListenAddr),
		DatabasePath:   getenv(envDatabasePath),
	}
	cfg.DBBusyTimeoutMS = parseIntSetting(envDBBusyTimeout, getenv(envDBBusyTimeout), defaultDBBusyTimeoutMS, &found)
	cfg.DBWALEnabled = parseBoolSetting(envDBWALEnabled, getenv(envDBWALEnabled), false, &found)
	cfg.MetricsEnabled = parseBoolSetting(envMetricsEnabled, getenv(envMetricsEnabled), false, &found)

	if err := cfg.Validate(); err != nil {
		var invalid *ValidationError
		if errors.As(err, &invalid) {
			found = append(found, invalid.Problems...)
		} else {
			// 理论上不可达：Validate 只返回 ValidationError。
			return nil, fmt.Errorf("config: validate: %w", err)
		}
	}

	if err := found.err(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// Validate 校验已加载配置的取值。
//
// 启动期由 Load 调用；运行期由 /readyz 的 config 检查复用（docs/observability.md 7.2）。
func (c *Config) Validate() error {
	var found problems

	checkEnum(&found, envAppEnv, c.AppEnv, []string{EnvDev, EnvTest, EnvProd}, true)
	checkEnum(&found, envLogLevel, c.LogLevel, []string{LogLevelDebug, LogLevelInfo, LogLevelWarn, LogLevelError}, true)
	checkEnum(&found, envLogFormat, c.LogFormat, []string{LogFormatJSON, LogFormatText}, true)

	if c.DatabasePath == "" {
		found.add(envDatabasePath, "required but not set")
	}

	if c.DBBusyTimeoutMS < MinDBBusyTimeoutMS || c.DBBusyTimeoutMS > MaxDBBusyTimeoutMS {
		found.add(envDBBusyTimeout, fmt.Sprintf("must be within %d..%d", MinDBBusyTimeoutMS, MaxDBBusyTimeoutMS))
	}

	if err := validateListenAddr(c.HTTPListenAddr); err != nil {
		found.add(envHTTPListenAddr, err.Error())
	}

	return found.err()
}

func valueOrDefault(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

func parseIntSetting(variable, raw string, fallback int, found *problems) int {
	if raw == "" {
		return fallback
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		found.add(variable, "must be a base-10 integer")
		return fallback
	}
	return n
}

// parseBoolSetting 解析布尔配置。
//
// 接受 true / false（大小写不敏感）与 1 / 0；其余拼写（如 yes、on）一律非法，
// 不做猜测（docs/config-reference.md 2.5 把 1/0 是否接受交给代码决定）。
func parseBoolSetting(variable, raw string, fallback bool, found *problems) bool {
	if raw == "" {
		return fallback
	}
	switch strings.ToLower(raw) {
	case "true", "1":
		return true
	case "false", "0":
		return false
	}
	found.add(variable, "must be one of true, false, 1, 0")
	return fallback
}

func checkEnum(found *problems, variable, value string, allowed []string, required bool) {
	if value == "" {
		if required {
			found.add(variable, "required but not set")
		}
		return
	}
	for _, candidate := range allowed {
		if value == candidate {
			return
		}
	}
	found.add(variable, "must be one of "+strings.Join(allowed, ", "))
}

// validateListenAddr 校验 host:port 形式；端口必须是 1..65535 的十进制数字。
// 默认只监听环回地址，监听 0.0.0.0 属于运维决策，不在校验层拦截。
func validateListenAddr(addr string) error {
	if addr == "" {
		return errors.New("required but not set")
	}
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return errors.New("must be host:port")
	}
	n, err := strconv.Atoi(port)
	if err != nil {
		return errors.New("port must be a base-10 integer")
	}
	if n < 1 || n > 65535 {
		return errors.New("port must be within 1..65535")
	}
	return nil
}
