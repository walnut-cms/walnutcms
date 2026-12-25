package systemupdate

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/http"
	"net/url"
	"os"
)

// ControllerTLS is deliberately independent of application JWT credentials.
// Application workloads receive client credentials, never deployment access.
func ControllerTLS(caFile, certFile, keyFile string, server bool) (*tls.Config, error) {
	ca, err := os.ReadFile(caFile)
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca) {
		return nil, errors.New("invalid controller CA")
	}
	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return nil, err
	}
	config := &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}}
	if server {
		config.ClientCAs = pool
		config.ClientAuth = tls.RequireAndVerifyClientCert
	} else {
		config.RootCAs = pool
	}
	return config, nil
}

func controllerTransport(endpoint, ca, cert, key string) (*http.Transport, string, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return nil, "", errors.New("controller endpoint must be an HTTPS origin")
	}
	tlsConfig, err := ControllerTLS(ca, cert, key, false)
	if err != nil {
		return nil, "", err
	}
	return &http.Transport{TLSClientConfig: tlsConfig}, "https://" + u.Host, nil
}
