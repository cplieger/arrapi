package transport

import (
	"cmp"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/cplieger/go/httpclient/v2"
)

// Config is the resolved client configuration the service packages' options fill.
// New applies the defaults and clamps; the zero value is valid.
type Config struct {
	HTTPClient *http.Client // nil: the default pooled client with the redirect policy of redirect.go
	Logger     *slog.Logger // nil: slog.Default() at each record, see Log
	// Proxy is the default client's http.Transport.Proxy; nil dials direct. New
	// refuses it beside HTTPClient.
	Proxy       func(*http.Request) (*url.URL, error)
	Observer    httpclient.Observer // the attempt loop reports each call's attempts and outcome to it; the zero value reports nothing
	MaxAttempts int                 // < 1: the default 3
	BaseDelay   time.Duration       // <= 0: 1s
	Timeout     time.Duration       // <= 0: 120s
	LogErrText  bool                // a record's error attribute is the error itself; false: its kind's word
}

const (
	defaultMaxAttempts = 3
	defaultBaseDelay   = time.Second
	// defaultTimeout bounds one attempt, its body read included, when the caller's
	// context has no deadline; generous enough for a full library list.
	defaultTimeout = 120 * time.Second
)

// Log is the logger of a record written now: an app may set its default logger after New.
func (cfg *Config) Log() *slog.Logger { return cmp.Or(cfg.Logger, slog.Default()) }

func (cfg Config) resolved() Config {
	if cfg.MaxAttempts < 1 {
		cfg.MaxAttempts = defaultMaxAttempts
	}
	if cfg.BaseDelay <= 0 {
		cfg.BaseDelay = defaultBaseDelay
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = defaultTimeout
	}
	return cfg
}
