package daemon

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"github.com/tbrandenburg/agentiplex/internal/security"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"github.com/tbrandenburg/agentiplex/core"
	adapter "github.com/tbrandenburg/agentiplex/internal/adapters/a2a"
	"github.com/tbrandenburg/agentiplex/internal/api"
	"github.com/tbrandenburg/agentiplex/internal/buildversion"
	"github.com/tbrandenburg/agentiplex/internal/dashboard"
)

// newViper binds each known key to its AGENTIPLEX_* variable explicitly. AutomaticEnv
// would let a parent-key variable such as the CLI's AGENTIPLEX_SERVER shadow every server.* key.
func newViper(defaults map[string]any) *viper.Viper {
	v := viper.New()
	v.SetEnvPrefix("AGENTIPLEX")
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_", "-", "_"))
	for k, value := range defaults {
		v.SetDefault(k, value)
		if err := v.BindEnv(k); err != nil {
			panic(err)
		}
	}
	return v
}

func Command() *cobra.Command {
	d := core.DefaultConfig()
	home, _ := os.UserHomeDir()
	storageDefault := defaultStoragePath(os.Getenv("XDG_STATE_HOME"), home)
	defaults := map[string]any{
		"server.listen": "127.0.0.1:8080", "server.public_url": "", "server.allowed_browser_origins": []string{}, "server.trusted_network": false, "protocols.mcp.enabled": false, "observability.dashboard": true, "observability.dashboard_schema": "", "observability.dashboard_theme": "cxd", "observability.dashboard_refresh_interval": 2 * time.Second,
		"security.operator_token_file": "", "security.agent_token_files": map[string]string{}, "security.viewer_token_file": "", "server.tls_cert_file": "", "server.tls_key_file": "", "broker.token_file": "", "broker.credentials_file": "", "broker.ca_file": "", "delivery.ca_file": "",
		"broker.mode": d.BrokerMode, "broker.url": "", "broker.storage": storageDefault, "broker.replicas": d.Replicas, "broker.sync": "always",
		"registry.namespace": d.Namespace, "registry.allow_command_registration": false, "registry.health_interval": d.HealthInterval, "delivery.allowed_origins": []string{}, "delivery.timeout": d.Timeout,
		"delivery.workers": d.Workers, "delivery.retry_delay": d.RetryDelay, "delivery.max_attempts": d.MaxAttempts, "delivery.task_poll_interval": d.TaskPollInterval, "delivery.retention": 7 * 24 * time.Hour,
	}
	v := newViper(defaults)
	var config string
	cmd := &cobra.Command{Use: "agentiplexd", Short: "Agentiplex collaboration daemon", Version: buildversion.Version(), SilenceUsage: true, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		var raw []byte
		if config != "" {
			var err error
			raw, err = os.ReadFile(config)
			if err != nil {
				return err
			}
		}
		files, err := outboundCredentialFiles(raw, "token_files", os.Getenv("AGENTIPLEX_DELIVERY_TOKEN_FILES"))
		if err != nil {
			return err
		}
		mcpKeys, err := outboundCredentialFiles(raw, "x_mcp_key_files", os.Getenv("AGENTIPLEX_DELIVERY_X_MCP_KEY_FILES"))
		if err != nil {
			return err
		}
		if config != "" {
			v.SetConfigFile(config)
			if err = v.ReadConfig(bytes.NewReader(raw)); err != nil {
				return err
			}
		}
		cfg := core.Config{BrokerMode: v.GetString("broker.mode"), BrokerURL: v.GetString("broker.url"), BrokerTokenFile: v.GetString("broker.token_file"), BrokerCredentialsFile: v.GetString("broker.credentials_file"), BrokerCAFile: v.GetString("broker.ca_file"), OutboundCAFile: v.GetString("delivery.ca_file"), Storage: v.GetString("broker.storage"), Replicas: v.GetInt("broker.replicas"), Namespace: v.GetString("registry.namespace"), AllowedOrigins: v.GetStringSlice("delivery.allowed_origins"), Timeout: v.GetDuration("delivery.timeout"), RetryDelay: v.GetDuration("delivery.retry_delay"), Workers: v.GetInt("delivery.workers"), MaxAttempts: v.GetInt("delivery.max_attempts"), TaskPollInterval: v.GetDuration("delivery.task_poll_interval"), HealthInterval: v.GetDuration("registry.health_interval"), Retention: v.GetDuration("delivery.retention"), AllowCommandACP: v.GetBool("registry.allow_command_registration")}
		cfg.OutboundMCPKeyFiles = mcpKeys
		var reg core.Registry
		if config != "" {
			if reg, err = core.ParseRegistry(raw); err != nil {
				return err
			}
		}
		secure := v.GetString("security.operator_token_file") != ""
		agentFiles, err := reg.AgentTokenFiles(v.GetStringMapString("security.agent_token_files"), secure)
		if err != nil {
			return err
		}
		if cfg.OutboundTokenFiles, err = reg.OutboundTokenFiles(files); err != nil {
			return err
		}
		sync, err := parseSync(v.GetString("broker.sync"))
		if err != nil {
			return err
		}
		cfg.BrokerSync = sync
		if cfg.BrokerMode == "external" && v.GetString("broker.sync") != "always" {
			slog.Warn("broker.sync is ignored with broker.mode=external")
		}
		origins, err := security.NewOriginSet(v.GetStringSlice("server.allowed_browser_origins"))
		if err != nil {
			return err
		}
		auth, err := security.New(security.Config{BrowserOrigins: origins, OperatorFile: v.GetString("security.operator_token_file"), AgentFiles: agentFiles, ViewerFile: v.GetString("security.viewer_token_file")})
		if err != nil {
			return err
		}
		if cfg.BrokerMode == "embedded" {
			if cfg.Storage == "" {
				return errors.New("embedded storage path unavailable or empty; set --storage or AGENTIPLEX_BROKER_STORAGE")
			}
			if cfg.Storage == storageDefault {
				if err := prepareDefaultStorage(cfg.Storage); err != nil {
					return err
				}
			}
		}
		return run(cmd.Context(), cfg, v.GetString("server.listen"), v.GetString("server.public_url"), v.GetBool("server.trusted_network"), v.GetBool("observability.dashboard"), v.GetBool("protocols.mcp.enabled"), dashboard.Config{Schema: v.GetString("observability.dashboard_schema"), Theme: v.GetString("observability.dashboard_theme"), Refresh: v.GetDuration("observability.dashboard_refresh_interval")}, reg, auth, v.GetString("server.tls_cert_file"), v.GetString("server.tls_key_file"), origins)
	}}
	f := cmd.Flags()
	f.StringVar(&config, "config", "", "configuration YAML file")
	f.String("listen", "127.0.0.1:8080", "HTTP listen address")
	f.String("public-url", "", "advertised HTTP(S) origin; required on non-loopback listeners")
	f.Bool("mcp", false, "enable MCP Streamable HTTP (authentication and TLS required off loopback)")
	f.Bool("dashboard", true, "enable embedded read-only dashboard")
	f.String("dashboard-schema", "", "trusted AMIS JSON page schema file")
	f.String("dashboard-theme", "cxd", "AMIS theme: cxd, antd, ang, dark")
	f.Duration("dashboard-refresh-interval", 2*time.Second, "default dashboard refresh interval")
	f.Bool("trusted-network", false, "explicitly permit non-loopback bind for isolated trusted demo networks")
	f.String("broker-mode", d.BrokerMode, "embedded or external")
	f.String("broker-url", "", "external NATS URL")
	f.String("storage", storageDefault, "embedded JetStream storage directory (default: $XDG_STATE_HOME/agentiplex or ~/.local/state/agentiplex)")
	f.String("namespace", d.Namespace, "NATS resource namespace")
	f.Int("workers", d.Workers, "bounded outbound delivery workers (1–16; zero uses default)")
	f.Duration("task-poll-interval", d.TaskPollInterval, "accepted task observation interval; zero inherits delivery retry delay")
	f.Duration("health-interval", d.HealthInterval, "periodic card observation interval; zero disables")
	for key, flag := range map[string]string{"server.listen": "listen", "server.public_url": "public-url", "server.trusted_network": "trusted-network", "protocols.mcp.enabled": "mcp", "observability.dashboard": "dashboard", "observability.dashboard_schema": "dashboard-schema", "observability.dashboard_theme": "dashboard-theme", "observability.dashboard_refresh_interval": "dashboard-refresh-interval", "broker.mode": "broker-mode", "broker.url": "broker-url", "broker.storage": "storage", "registry.namespace": "namespace", "registry.health_interval": "health-interval", "delivery.task_poll_interval": "task-poll-interval", "delivery.workers": "workers"} {
		_ = v.BindPFlag(key, f.Lookup(flag))
	}
	return cmd
}

func run(ctx context.Context, cfg core.Config, listen, publicURL string, trusted, dashboardEnabled, mcpEnabled bool, dashboardConfig dashboard.Config, reg core.Registry, auth *security.Auth, certFile, keyFile string, origins security.OriginSet) error {
	var ui *dashboard.UI
	if dashboardEnabled {
		var err error
		ui, err = dashboard.New(dashboardConfig)
		if err != nil {
			return err
		}
	}
	host, _, err := net.SplitHostPort(listen)
	if err != nil {
		return err
	}
	ip, parseErr := netip.ParseAddr(host)
	if (certFile == "") != (keyFile == "") {
		return errors.New("both TLS certificate and key are required")
	}
	if auth != nil && (certFile == "" || !strings.HasPrefix(publicURL, "https://")) {
		return errors.New("authenticated service requires TLS certificate, key and explicit HTTPS public URL")
	}
	if auth != nil && dashboardEnabled && !auth.HasViewer() {
		return errors.New("authenticated dashboard requires a viewer credential or --dashboard=false")
	}
	if mcpEnabled && auth == nil && (parseErr != nil || !ip.Unmap().IsLoopback()) {
		return errors.New("MCP requires a literal loopback listener; remote access is not supported")
	}
	if auth == nil && !trusted && (parseErr != nil || !ip.Unmap().IsLoopback()) {
		return errors.New("non-loopback bind requires authenticated TLS or explicit isolated --trusted-network demo mode")
	}
	if cfg.AllowCommandACP && auth == nil && (parseErr != nil || !ip.Unmap().IsLoopback()) {
		return errors.New("registry.allow_command_registration grants process execution: it requires operator authentication or a literal loopback listener")
	}
	ln, err := net.Listen("tcp", listen)
	if err != nil {
		return err
	}
	defer ln.Close()
	publicURL, err = adapter.PublicURL(publicURL, ln.Addr().String())
	if err != nil {
		return err
	}
	if (certFile != "") != strings.HasPrefix(publicURL, "https://") {
		return errors.New("public URL scheme must match listener TLS configuration")
	}
	var tlsConfig *tls.Config
	if certFile != "" {
		pair, e := tls.LoadX509KeyPair(certFile, keyFile)
		if e != nil {
			return errors.New("cannot load TLS certificate/key")
		}
		tlsConfig = &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{pair}}
	}
	b, err := core.OpenConfigured(ctx, cfg, reg)
	if err != nil {
		return err
	}
	defer b.Close()
	srv := NewServer(api.HandlerBrowser(b, ui, publicURL, mcpEnabled, auth, origins), tlsConfig, cfg.Timeout)
	result := make(chan error, 1)
	go func() {
		if tlsConfig != nil {
			result <- srv.ServeTLS(ln, "", "")
		} else {
			result <- srv.Serve(ln)
		}
	}()
	if cfg.BrokerMode == "embedded" {
		slog.Info("embedded storage", "path", cfg.Storage)
	}
	slog.Info("agentiplexd ready", "listen", ln.Addr().String(), "broker_mode", cfg.BrokerMode, "namespace", cfg.Namespace)
	select {
	case err := <-result:
		if !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("HTTP server: %w", err)
		}
	case <-ctx.Done():
		stop, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(stop); err != nil {
			_ = srv.Close()
			return err
		}
	}
	return nil
}

// NewServer applies the daemon's HTTP deadlines; explicit MCP and wait/stream handlers clear their own deadlines.
func NewServer(h http.Handler, tlsConfig *tls.Config, timeout time.Duration) *http.Server {
	return &http.Server{Handler: h, TLSConfig: tlsConfig, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: timeout + 15*time.Second, IdleTimeout: 30 * time.Second}
}

// parseSync maps broker.sync ("always" or a duration) to an fsync interval; zero means every write.
func parseSync(raw string) (time.Duration, error) {
	if raw == "" || raw == "always" {
		return 0, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		return 0, errors.New(`broker.sync must be "always" or a positive duration such as 2m`)
	}
	return d, nil
}
