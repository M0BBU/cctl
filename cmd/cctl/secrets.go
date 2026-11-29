package main

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"os"
	"time"

	"google.golang.org/protobuf/encoding/protojson"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
	"k8s.io/client-go/util/cert"
	"k8s.io/client-go/util/keyutil"
	"sigs.k8s.io/yaml"

	agentv1 "github.com/M0BBU/cctl/gen/cctl/agent/v1"
)

const (
	_adminUser = "cctl-admin"

	_keyBits            = 2048
	_clientCertLifetime = 365 * 24 * time.Hour
)

// clusterSecrets is secrets.yaml: everything secret about a cluster.
type clusterSecrets struct {
	// PKI is the cluster's CAs, which every control plane node gets.
	PKI *agentv1.PKI
}

// secretsFile is how clusterSecrets is laid out in the file. PKI is protojson.
type secretsFile struct {
	PKI json.RawMessage `json:"pki"`
}

func saveSecrets(path string, secrets *clusterSecrets) error {
	pki, err := protojson.Marshal(secrets.PKI)
	if err != nil {
		return err
	}
	data, err := yaml.Marshal(secretsFile{PKI: pki})
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// loadSecrets reads the secrets file saveSecrets wrote.
func loadSecrets(path string) (*clusterSecrets, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var file secretsFile
	if err := yaml.UnmarshalStrict(data, &file); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	var pki agentv1.PKI
	if err := protojson.Unmarshal(file.PKI, &pki); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	for _, pair := range []*agentv1.KeyPair{
		pki.Ca,
		pki.FrontProxyCa,
		pki.EtcdCa,
		pki.ServiceAccount,
	} {
		if pair.GetCert() == "" || pair.GetKey() == "" {
			return nil, fmt.Errorf("%s is missing a cert or key", path)
		}
	}
	return &clusterSecrets{PKI: &pki}, nil
}

// newAdminKubeconfig names its entries after the cluster, so that kubeconfigs
// of different clusters can be merged.
func newAdminKubeconfig(cluster string, ca *agentv1.KeyPair, server string) ([]byte, error) {
	admin, err := newClientCert(ca, _adminUser, "kubeadm:cluster-admins")
	if err != nil {
		return nil, err
	}
	user := cluster + "-admin"
	cfg := clientcmdapi.NewConfig()
	cfg.Clusters[cluster] = &clientcmdapi.Cluster{
		Server:                   server,
		CertificateAuthorityData: []byte(ca.Cert),
	}
	cfg.AuthInfos[user] = &clientcmdapi.AuthInfo{
		ClientCertificateData: []byte(admin.Cert),
		ClientKeyData:         []byte(admin.Key),
	}
	cfg.Contexts[cluster] = &clientcmdapi.Context{
		Cluster:  cluster,
		AuthInfo: user,
	}
	cfg.CurrentContext = cluster
	return clientcmd.Write(*cfg)
}

// newPKI generates the CAs every control plane node shares, with kubeadm's
// names.
func newPKI() (*agentv1.PKI, error) {
	var pki agentv1.PKI
	var err error
	if pki.Ca, err = newCA("kubernetes"); err != nil {
		return nil, fmt.Errorf("ca: %w", err)
	}
	if pki.FrontProxyCa, err = newCA("front-proxy-ca"); err != nil {
		return nil, fmt.Errorf("front proxy ca: %w", err)
	}
	if pki.EtcdCa, err = newCA("etcd-ca"); err != nil {
		return nil, fmt.Errorf("etcd ca: %w", err)
	}
	if pki.ServiceAccount, err = newServiceAccountKey(); err != nil {
		return nil, fmt.Errorf("service account key: %w", err)
	}
	return &pki, nil
}

// newCA creates a self-signed CA. valid for 10 years.
func newCA(commonName string) (*agentv1.KeyPair, error) {
	key, err := rsa.GenerateKey(rand.Reader, _keyBits)
	if err != nil {
		return nil, err
	}
	crt, err := cert.NewSelfSignedCACert(cert.Config{CommonName: commonName}, key)
	if err != nil {
		return nil, err
	}
	crtPEM, err := cert.EncodeCertificates(crt)
	if err != nil {
		return nil, err
	}
	keyPEM, err := keyutil.MarshalPrivateKeyToPEM(key)
	if err != nil {
		return nil, err
	}
	return &agentv1.KeyPair{Cert: string(crtPEM), Key: string(keyPEM)}, nil
}

// newServiceAccountKey creates the key pair that signs service account
// tokens.
func newServiceAccountKey() (*agentv1.KeyPair, error) {
	key, err := rsa.GenerateKey(rand.Reader, _keyBits)
	if err != nil {
		return nil, err
	}
	pub, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return nil, err
	}
	keyPEM, err := keyutil.MarshalPrivateKeyToPEM(key)
	if err != nil {
		return nil, err
	}
	pubPEM := pem.EncodeToMemory(&pem.Block{Type: keyutil.PublicKeyBlockType, Bytes: pub})
	return &agentv1.KeyPair{Cert: string(pubPEM), Key: string(keyPEM)}, nil
}

// newClientCert creates a client certificate signed by ca.
func newClientCert(ca *agentv1.KeyPair, commonName string, orgs ...string) (*agentv1.KeyPair, error) {
	caCerts, err := cert.ParseCertsPEM([]byte(ca.Cert))
	if err != nil {
		return nil, err
	}
	caKey, err := keyutil.ParsePrivateKeyPEM([]byte(ca.Key))
	if err != nil {
		return nil, err
	}

	key, err := rsa.GenerateKey(rand.Reader, _keyBits)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		Subject:     pkix.Name{CommonName: commonName, Organization: orgs},
		NotBefore:   now.Add(-5 * time.Minute), // tolerate clock skew
		NotAfter:    now.Add(_clientCertLifetime),
		KeyUsage:    x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, caCerts[0], &key.PublicKey, caKey)
	if err != nil {
		return nil, err
	}
	keyPEM, err := keyutil.MarshalPrivateKeyToPEM(key)
	if err != nil {
		return nil, err
	}
	certPEM := pem.EncodeToMemory(&pem.Block{
		Type:  cert.CertificateBlockType,
		Bytes: der,
	})
	return &agentv1.KeyPair{
		Cert: string(certPEM),
		Key:  string(keyPEM),
	}, nil
}
