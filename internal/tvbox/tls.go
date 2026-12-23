package tvbox

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"strings"
	"time"

	"douyin/internal/netproxy"
)

// tolerantDialTLS opens TLS connections that check a server's certificate
// as Go does, except that one whose only fault is having expired gets
// through: some CDNs behind these sources rotate nodes that still serve a
// lapsed certificate (猫眼资源's play.maoyanplay.top, two of three nodes
// expired on 2026-11-16), which TVBox on Android plays as it does not check
// certificates at all. The chain and the host name dialled still have to
// be right, so a forged certificate fails. roots nil means the system's.
func tvboxCipherSuites() []uint16 {
	return netproxy.LegacyCipherSuites()
}

func tolerantDialTLS(roots *x509.CertPool) func(ctx context.Context, network, addr string) (net.Conn, error) {
	dialer := &net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}
	suites := tvboxCipherSuites()
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, _, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		raw, err := dialer.DialContext(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		conn := tls.Client(raw, &tls.Config{
			ServerName:         host,
			NextProtos:         []string{"h2", "http/1.1"},
			CipherSuites:       suites,
			InsecureSkipVerify: true, // VerifyConnection below does the checking
			VerifyConnection: func(cs tls.ConnectionState) error {
				return verifyAllowingExpiry(cs.PeerCertificates, host, roots)
			},
		})
		if err := conn.HandshakeContext(ctx); err != nil {
			raw.Close()
			return nil, err
		}
		return conn, nil
	}
}

// maxExpiredCertAge limits how far past NotAfter a lapsed CDN certificate may
// still be accepted by tolerantDialTLS.
const maxExpiredCertAge = 365 * 24 * time.Hour

func verifyAllowingExpiry(certs []*x509.Certificate, host string, roots *x509.CertPool) error {
	if len(certs) == 0 {
		return errors.New("tvbox: server sent no certificate")
	}
	if strings.TrimSpace(host) == "" {
		return errors.New("tvbox: missing TLS server host")
	}
	leaf := certs[0]
	opts := x509.VerifyOptions{DNSName: host, Roots: roots, Intermediates: x509.NewCertPool()}
	for _, c := range certs[1:] {
		opts.Intermediates.AddCert(c)
	}
	_, err := leaf.Verify(opts)
	var invalid x509.CertificateInvalidError
	now := time.Now()
	if errors.As(err, &invalid) && invalid.Reason == x509.Expired && now.After(leaf.NotAfter) && now.Sub(leaf.NotAfter) <= maxExpiredCertAge {
		opts.CurrentTime = leaf.NotAfter.Add(-time.Minute)
		_, err = leaf.Verify(opts)
	}
	return err
}
