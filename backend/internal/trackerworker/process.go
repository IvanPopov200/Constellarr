package trackerworker

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func Start(ctx context.Context, dataDir string) (*Client, error) {
	binary := os.Getenv("PROWLARR_BINARY")
	if binary == "" {
		binary = "/opt/tracker-worker/Prowlarr"
		if _, err := os.Stat(binary); errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
	}
	binary, err := exec.LookPath(binary)
	if err != nil {
		return nil, errors.New("private tracker executable is unavailable")
	}
	port := 19698
	if v := os.Getenv("TRACKER_WORKER_PORT"); v != "" {
		port, err = strconv.Atoi(v)
		if err != nil || port < 1 || port > 65535 {
			return nil, errors.New("invalid TRACKER_WORKER_PORT")
		}
	}
	dir, err := filepath.Abs(filepath.Join(dataDir, ".tracker-worker"))
	if err != nil {
		return nil, err
	}
	if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("private tracker data directory must be a private directory with mode 0700")
	}

	key, err := installKey(dir)
	if err != nil {
		return nil, err
	}
	// The pinned certificate prevents another process on the loopback port from receiving credentials.
	temp, err := os.MkdirTemp("", "constellarr-tracker-")
	if err != nil {
		return nil, err
	}
	roots, err := workerCert(ctx, temp)
	if err != nil {
		os.RemoveAll(temp)
		return nil, err
	}
	config := struct {
		XMLName                                                           xml.Name `xml:"Config"`
		BindAddress, ApiKey, AuthenticationMethod, AuthenticationRequired string
		Port, SslPort                                                     int
		EnableSsl                                                         bool
		SslCertPath, LogLevel                                             string
		AnalyticsEnabled, UpdateAutomatically                             bool
	}{
		BindAddress: "127.0.0.1", ApiKey: key, AuthenticationMethod: "Forms", AuthenticationRequired: "Enabled",
		SslPort: port, EnableSsl: true, SslCertPath: filepath.Join(temp, "worker.pfx"), LogLevel: "off",
	}
	b, err := xml.Marshal(config)
	if err == nil {
		err = os.WriteFile(filepath.Join(dir, "config.xml"), b, 0600)
	}
	if err != nil {
		os.RemoveAll(temp)
		return nil, err
	}

	ctx, stop := context.WithCancel(ctx)
	client := &Client{
		stop: stop,
		base: "https://127.0.0.1:" + strconv.Itoa(port), key: key, done: make(chan struct{}),
		http: &http.Client{
			Transport:     &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
			Timeout:       45 * time.Second,
		},
	}
	go func() {
		defer close(client.done)
		defer os.RemoveAll(temp)
		for ctx.Err() == nil {
			cmd := exec.CommandContext(ctx, binary, "-nobrowser", "-data="+dir)
			// Limit inherited settings and isolate the worker from application and database secrets.
			for _, name := range []string{"PATH", "TZ", "LANG", "SSL_CERT_DIR", "SSL_CERT_FILE"} {
				if value, ok := os.LookupEnv(name); ok {
					cmd.Env = append(cmd.Env, name+"="+value)
				}
			}
			cmd.Env = append(cmd.Env, "HOME="+dir, "DOTNET_EnableDiagnostics=0", "DOTNET_CLI_TELEMETRY_OPTOUT=1")
			cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
			cmd.WaitDelay = 4 * time.Second
			_ = cmd.Run()
			if ctx.Err() != nil {
				return
			}
			slog.Warn("private tracker worker stopped; retrying in 10 seconds")
			select {
			case <-ctx.Done():
				return
			case <-time.After(10 * time.Second):
			}
		}
	}()
	return client, nil
}

func (c *Client) Close() {
	c.stop()
	<-c.done
	c.http.CloseIdleConnections()
}

func installKey(dir string) (string, error) {
	path := filepath.Join(dir, "api.key")
	if data, err := os.ReadFile(path); err == nil {
		value := strings.TrimSpace(string(data))
		if raw, err := hex.DecodeString(value); err == nil && len(raw) == 16 {
			return value, nil
		}
		return "", errors.New("invalid private tracker installation key")
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	value := hex.EncodeToString(raw[:])
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	_, err = f.WriteString(value)
	closeErr := f.Close()
	return value, errors.Join(err, closeErr)
}

func workerCert(ctx context.Context, dir string) (*x509.CertPool, error) {
	key := filepath.Join(dir, "key.pem")
	cert := filepath.Join(dir, "cert.pem")
	cmd := exec.CommandContext(ctx, "openssl", "req", "-x509", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:prime256v1", "-nodes", "-days", "3650", "-keyout", key, "-out", cert, "-subj", "/CN=Constellarr tracker worker", "-addext", "subjectAltName=IP:127.0.0.1")
	if cmd.Run() != nil {
		return nil, errors.New("openssl could not generate the private tracker certificate")
	}
	cmd = exec.CommandContext(ctx, "openssl", "pkcs12", "-export", "-in", cert, "-inkey", key, "-passout", "pass:", "-out", filepath.Join(dir, "worker.pfx"))
	if cmd.Run() != nil {
		return nil, errors.New("openssl could not export the private tracker certificate")
	}
	pem, err := os.ReadFile(cert)
	if err != nil {
		return nil, err
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(pem) {
		return nil, errors.New("invalid private tracker certificate")
	}
	return roots, nil
}
