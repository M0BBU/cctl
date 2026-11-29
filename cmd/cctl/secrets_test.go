package main

import (
	"crypto/rsa"
	"crypto/x509"
	"os"
	"path/filepath"
	"testing"

	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/client-go/util/cert"
	"k8s.io/client-go/util/keyutil"
)

func TestLoadSecretsIncomplete(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secrets.yaml")
	if err := os.WriteFile(path, []byte("pki:\n  ca:\n    cert: x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadSecrets(path); err == nil {
		t.Fatal("expected an error for a file missing keys")
	}
}

func TestNewAdminKubeconfig(t *testing.T) {
	ca, err := newCA("kubernetes")
	if err != nil {
		t.Fatal(err)
	}
	data, err := newAdminKubeconfig("test", ca, "https://127.0.0.1:6443")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := clientcmd.Load(data)
	if err != nil {
		t.Fatal(err)
	}
	cluster := cfg.Clusters[cfg.Contexts[cfg.CurrentContext].Cluster]
	if cluster.Server != "https://127.0.0.1:6443" || string(cluster.CertificateAuthorityData) != ca.Cert {
		t.Fatalf("cluster = %+v", cluster)
	}
	// It's usable as a client config.
	if _, err := clientcmd.RESTConfigFromKubeConfig(data); err != nil {
		t.Fatal(err)
	}
}

func TestNewClientCert(t *testing.T) {
	ca, err := newCA("kubernetes")
	if err != nil {
		t.Fatal(err)
	}
	client, err := newClientCert(ca, "cctl-admin", "kubeadm:cluster-admins")
	if err != nil {
		t.Fatal(err)
	}
	caCerts, err := cert.ParseCertsPEM([]byte(ca.Cert))
	if err != nil {
		t.Fatal(err)
	}
	certs, err := cert.ParseCertsPEM([]byte(client.Cert))
	if err != nil {
		t.Fatal(err)
	}
	crt := certs[0]

	roots := x509.NewCertPool()
	roots.AddCert(caCerts[0])
	if _, err := crt.Verify(x509.VerifyOptions{
		Roots:     roots,
		KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}); err != nil {
		t.Fatalf("not a client cert signed by the CA: %v", err)
	}
	if crt.Subject.CommonName != "cctl-admin" || crt.Subject.Organization[0] != "kubeadm:cluster-admins" {
		t.Fatalf("subject = %v", crt.Subject)
	}
}

func TestNewCA(t *testing.T) {
	ca, err := newCA("kubernetes")
	if err != nil {
		t.Fatal(err)
	}
	certs, err := cert.ParseCertsPEM([]byte(ca.Cert))
	if err != nil {
		t.Fatal(err)
	}
	crt := certs[0]
	if !crt.IsCA || crt.Subject.CommonName != "kubernetes" {
		t.Fatalf("got IsCA=%v CN=%q, want a CA named kubernetes", crt.IsCA, crt.Subject.CommonName)
	}
	if err := crt.CheckSignatureFrom(crt); err != nil {
		t.Fatalf("not self-signed: %v", err)
	}
	key, err := keyutil.ParsePrivateKeyPEM([]byte(ca.Key))
	if err != nil {
		t.Fatal(err)
	}
	if !key.(*rsa.PrivateKey).PublicKey.Equal(crt.PublicKey) {
		t.Fatal("key doesn't match the certificate")
	}
}

func TestNewServiceAccountKey(t *testing.T) {
	sa, err := newServiceAccountKey()
	if err != nil {
		t.Fatal(err)
	}
	pubs, err := keyutil.ParsePublicKeysPEM([]byte(sa.Cert))
	if err != nil {
		t.Fatal(err)
	}
	key, err := keyutil.ParsePrivateKeyPEM([]byte(sa.Key))
	if err != nil {
		t.Fatal(err)
	}
	if !key.(*rsa.PrivateKey).PublicKey.Equal(pubs[0]) {
		t.Fatal("public key doesn't match the private key")
	}
}
