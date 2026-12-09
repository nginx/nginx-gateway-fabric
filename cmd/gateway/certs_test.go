package main

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"testing"
	"time"

	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/nginx/nginx-gateway-fabric/v2/internal/controller/state/graph/shared/secrets"
)

func parseCertPEM(g *WithT, certPEM []byte) *x509.Certificate {
	block, _ := pem.Decode(certPEM)
	g.Expect(block).ToNot(BeNil())
	cert, err := x509.ParseCertificate(block.Bytes)
	g.Expect(err).ToNot(HaveOccurred())

	return cert
}

func TestGenerateCertificates(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	certConfig, err := generateCertificates("nginx", "default", "cluster.local", "svc")
	g.Expect(err).ToNot(HaveOccurred())
	g.Expect(certConfig).ToNot(BeNil())
	g.Expect(certConfig.caCertificate).ToNot(BeNil())
	g.Expect(certConfig.serverCertificate).ToNot(BeNil())
	g.Expect(certConfig.serverKey).ToNot(BeNil())
	g.Expect(certConfig.clientCertificate).ToNot(BeNil())
	g.Expect(certConfig.clientKey).ToNot(BeNil())

	caCert := parseCertPEM(g, certConfig.caCertificate)
	g.Expect(caCert.IsCA).To(BeTrue())
	g.Expect(caCert.PublicKeyAlgorithm).To(Equal(x509.MLDSA))
	g.Expect(caCert.SignatureAlgorithm).To(Equal(x509.MLDSA87))

	pool := x509.NewCertPool()
	g.Expect(pool.AppendCertsFromPEM(certConfig.caCertificate)).To(BeTrue())

	serverCert := parseCertPEM(g, certConfig.serverCertificate)
	g.Expect(serverCert.PublicKeyAlgorithm).To(Equal(x509.MLDSA))
	g.Expect(serverCert.SignatureAlgorithm).To(Equal(x509.MLDSA87))
	g.Expect(serverCert.KeyUsage).To(Equal(x509.KeyUsageDigitalSignature))
	g.Expect(caCert.SubjectKeyId).ToNot(BeEmpty())

	_, err = serverCert.Verify(x509.VerifyOptions{
		DNSName: "nginx.default.svc",
		Roots:   pool,
	})
	g.Expect(err).ToNot(HaveOccurred())

	clientCert := parseCertPEM(g, certConfig.clientCertificate)
	g.Expect(clientCert.PublicKeyAlgorithm).To(Equal(x509.MLDSA))
	g.Expect(clientCert.SignatureAlgorithm).To(Equal(x509.MLDSA87))

	_, err = clientCert.Verify(x509.VerifyOptions{
		DNSName:   "*.cluster.local",
		Roots:     pool,
		KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	})
	g.Expect(err).ToNot(HaveOccurred())

	// the generated key pairs must be loadable the same way the control plane and agent load them
	_, err = tls.X509KeyPair(certConfig.serverCertificate, certConfig.serverKey)
	g.Expect(err).ToNot(HaveOccurred())
	_, err = tls.X509KeyPair(certConfig.clientCertificate, certConfig.clientKey)
	g.Expect(err).ToNot(HaveOccurred())
}

func TestGenerateCertificatesWithCustomServerTLSDomain(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	certConfig, err := generateCertificates("nginx", "default", "cluster.local", "internal.mycompany.com")
	g.Expect(err).ToNot(HaveOccurred())

	pool := x509.NewCertPool()
	g.Expect(pool.AppendCertsFromPEM(certConfig.caCertificate)).To(BeTrue())

	serverCert := parseCertPEM(g, certConfig.serverCertificate)

	_, err = serverCert.Verify(x509.VerifyOptions{
		DNSName: "nginx.default.internal.mycompany.com",
		Roots:   pool,
	})
	g.Expect(err).ToNot(HaveOccurred())
}

func TestGeneratedCertificatesMutualTLS(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	certConfig, err := generateCertificates("nginx", "default", "cluster.local", "svc")
	g.Expect(err).ToNot(HaveOccurred())

	pool := x509.NewCertPool()
	g.Expect(pool.AppendCertsFromPEM(certConfig.caCertificate)).To(BeTrue())

	serverKeyPair, err := tls.X509KeyPair(certConfig.serverCertificate, certConfig.serverKey)
	g.Expect(err).ToNot(HaveOccurred())
	clientKeyPair, err := tls.X509KeyPair(certConfig.clientCertificate, certConfig.clientKey)
	g.Expect(err).ToNot(HaveOccurred())

	listener, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{serverKeyPair},
		ClientCAs:    pool,
		ClientAuth:   tls.RequireAndVerifyClientCert,
	})
	g.Expect(err).ToNot(HaveOccurred())
	defer listener.Close()

	serverErr := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			serverErr <- err
			return
		}
		defer conn.Close()

		tlsConn, ok := conn.(*tls.Conn)
		if !ok {
			serverErr <- fmt.Errorf("expected *tls.Conn, got %T", conn)
			return
		}

		serverErr <- tlsConn.HandshakeContext(t.Context())
	}()

	dialer := &tls.Dialer{
		Config: &tls.Config{
			MinVersion:   tls.VersionTLS13,
			ServerName:   "nginx.default.svc",
			RootCAs:      pool,
			Certificates: []tls.Certificate{clientKeyPair},
		},
	}
	rawConn, err := dialer.DialContext(t.Context(), "tcp", listener.Addr().String())
	g.Expect(err).ToNot(HaveOccurred())
	defer rawConn.Close()

	conn, ok := rawConn.(*tls.Conn)
	g.Expect(ok).To(BeTrue())

	// the client only learns of a client certificate rejection once it reads from the connection
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, _ = conn.Read(make([]byte, 1))

	g.Expect(<-serverErr).To(Succeed())
	g.Expect(conn.ConnectionState().Version).To(Equal(uint16(tls.VersionTLS13)))
}

func TestCreateSecrets(t *testing.T) {
	t.Parallel()

	fakeClient := fake.NewFakeClient()

	tests := []struct {
		name      string
		overwrite bool
	}{
		{
			name:      "doesn't overwrite on updates",
			overwrite: false,
		},
		{
			name:      "overwrites on updates",
			overwrite: true,
		},
	}

	verifySecrets := func(g *WithT, name string, overwrite bool) {
		certConfig, err := generateCertificates("nginx", "default", "cluster.local", "svc")
		g.Expect(err).ToNot(HaveOccurred())
		g.Expect(certConfig).ToNot(BeNil())

		serverSecretName := fmt.Sprintf("%s-server-secret", name)
		clientSecretName := fmt.Sprintf("%s-client-secret", name)
		err = createSecrets(t.Context(), fakeClient, certConfig, serverSecretName, clientSecretName, "default", overwrite)
		g.Expect(err).ToNot(HaveOccurred())

		serverSecret := &corev1.Secret{}
		err = fakeClient.Get(t.Context(), client.ObjectKey{Name: serverSecretName, Namespace: "default"}, serverSecret)
		g.Expect(err).ToNot(HaveOccurred())
		g.Expect(serverSecret.Data[secrets.CAKey]).To(Equal(certConfig.caCertificate))
		g.Expect(serverSecret.Data[secrets.TLSCertKey]).To(Equal(certConfig.serverCertificate))
		g.Expect(serverSecret.Data[secrets.TLSKeyKey]).To(Equal(certConfig.serverKey))

		clientSecret := &corev1.Secret{}
		err = fakeClient.Get(t.Context(), client.ObjectKey{Name: clientSecretName, Namespace: "default"}, clientSecret)
		g.Expect(err).ToNot(HaveOccurred())
		g.Expect(clientSecret.Data[secrets.CAKey]).To(Equal(certConfig.caCertificate))
		g.Expect(clientSecret.Data[secrets.TLSCertKey]).To(Equal(certConfig.clientCertificate))
		g.Expect(clientSecret.Data[secrets.TLSKeyKey]).To(Equal(certConfig.clientKey))

		// If overwrite is false, then no updates should occur. If true, then updates should occur.
		newCertConfig, err := generateCertificates("nginx", "default", "new-DNS-name", "svc")
		g.Expect(err).ToNot(HaveOccurred())
		g.Expect(newCertConfig).ToNot(BeNil())
		g.Expect(newCertConfig).ToNot(Equal(certConfig))

		err = createSecrets(t.Context(), fakeClient, newCertConfig, serverSecretName, clientSecretName, "default", overwrite)
		g.Expect(err).ToNot(HaveOccurred())

		expCertConfig := certConfig
		if overwrite {
			expCertConfig = newCertConfig
		}

		err = fakeClient.Get(t.Context(), client.ObjectKey{Name: serverSecretName, Namespace: "default"}, serverSecret)
		g.Expect(err).ToNot(HaveOccurred())
		g.Expect(serverSecret.Data[secrets.TLSCertKey]).To(Equal(expCertConfig.serverCertificate))

		err = fakeClient.Get(t.Context(), client.ObjectKey{Name: clientSecretName, Namespace: "default"}, clientSecret)
		g.Expect(err).ToNot(HaveOccurred())
		g.Expect(clientSecret.Data[secrets.TLSCertKey]).To(Equal(expCertConfig.clientCertificate))
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)

			name := "no-overwrite"
			if test.overwrite {
				name = "overwrite"
			}

			verifySecrets(g, name, test.overwrite)
		})
	}
}
