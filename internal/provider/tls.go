package provider

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"

	kividbv1alpha1 "github.com/kividbio/kividb-operator/api/v1alpha1"
	corev1alpha1 "github.com/openeverest/openeverest/v2/api/core/v1alpha1"
	"github.com/openeverest/openeverest/v2/provider-runtime/controller"

	"github.com/kividbio/openeverest-provider-kividb/definition"
	"github.com/kividbio/openeverest-provider-kividb/definition/components"
	"github.com/kividbio/openeverest-provider-kividb/internal/common"
)

const (
	// tlsPort is the TLS listener's port, the kividb-operator's default.
	tlsPort int32 = 6443

	// tlsCertValidity is how long a generated certificate is valid. The
	// provider does not renew it; see README, "Engine variants and TLS".
	tlsCertValidity = 10 * 365 * 24 * time.Hour

	tlsCertKey = "tls.crt"
	tlsKeyKey  = "tls.key"
	tlsCAKey   = "ca.crt"
)

// engineParameters decodes spec.components.engine.parameters. Parameters
// that do not decode count as unset: the runtime checks them against the
// published schema before Validate and Sync.
func engineParameters(in *corev1alpha1.Instance) components.KividbParameters {
	var params components.KividbParameters
	if engine, ok := in.Spec.Components[common.ComponentEngine]; ok &&
		engine.Parameters != nil && len(engine.Parameters.Raw) > 0 {
		_ = json.Unmarshal(engine.Parameters.Raw, &params)
	}
	return params
}

// variantOf is the engine build the Instance asks for, standard by default.
func variantOf(in *corev1alpha1.Instance) components.Variant {
	if v := engineParameters(in).Variant; v != "" {
		return v
	}
	return components.VariantStandard
}

// instanceParameters decodes spec.parameters.
func instanceParameters(in *corev1alpha1.Instance) definition.Parameters {
	var params definition.Parameters
	if raw := in.Spec.Parameters; raw != nil && len(raw.Raw) > 0 {
		_ = json.Unmarshal(raw.Raw, &params)
	}
	return params
}

// tlsOf returns the TLS parameters when TLS is enabled, else nil.
func tlsOf(in *corev1alpha1.Instance) *definition.TLSParameters {
	if t := instanceParameters(in).TLS; t != nil && t.Enabled {
		return t
	}
	return nil
}

// variantImage is the image of a build: the standard image's tag with the
// variant's suffix (docker.io/kividb/kividb:v1.3.0 -> ...:v1.3.0-lua). An
// image pinned by digest or without a tag is returned as it is.
func variantImage(image string, v components.Variant) string {
	if v == "" || v == components.VariantStandard || strings.Contains(image, "@") {
		return image
	}
	slash := strings.LastIndex(image, "/")
	colon := strings.LastIndex(image, ":")
	if colon <= slash {
		return image
	}
	suffix := "-" + string(v)
	if strings.HasSuffix(image, suffix) {
		return image
	}
	return image + suffix
}

// operatorVariant is the kividb-operator's name for a build.
func operatorVariant(v components.Variant) kividbv1alpha1.KividbVariant {
	switch v {
	case components.VariantLua:
		return kividbv1alpha1.VariantLua
	case components.VariantTLS:
		return kividbv1alpha1.VariantTLS
	case components.VariantFull:
		return kividbv1alpha1.VariantFull
	}
	return kividbv1alpha1.VariantStandard
}

// tlsSecretName is the Secret the provider generates the certificate into.
func tlsSecretName(instance string) string { return instance + "-tls" }

// certificateSecret is the Secret holding the server certificate: the
// user's, or the generated one.
func certificateSecret(instance string, t *definition.TLSParameters) string {
	if t.CertificateSecretName != "" {
		return t.CertificateSecretName
	}
	return tlsSecretName(instance)
}

// ensureTLSSecret generates the CA and the server certificate into
// <name>-tls when TLS is on and no Secret was named. An existing Secret is
// kept as it is, so the certificate does not change on every Sync.
func ensureTLSSecret(c *controller.Context) error {
	t := tlsOf(c.Instance())
	if t == nil || t.CertificateSecretName != "" {
		return nil
	}
	name := tlsSecretName(c.Name())
	exists, err := c.Exists(&corev1.Secret{}, name)
	if err != nil || exists {
		return err
	}
	data, err := generateCertificate(c.Name(), c.Namespace(), time.Now())
	if err != nil {
		return fmt.Errorf("generating the TLS certificate: %w", err)
	}
	return c.Apply(&corev1.Secret{
		ObjectMeta: c.ObjectMeta(name),
		Type:       corev1.SecretTypeTLS,
		Data:       data,
	})
}

// certificateNames are the DNS names a client may use for the instance: its
// Services and pods, short and qualified.
func certificateNames(instance, namespace string) []string {
	var names []string
	for _, svc := range []string{instance + "-master", instance + "-replicas", instance, instance + "-headless", "*." + instance + "-headless"} {
		names = append(names, svc, svc+"."+namespace, svc+"."+namespace+".svc", svc+"."+namespace+".svc.cluster.local")
	}
	return append(names, "localhost")
}

// generateCertificate makes a CA and a server certificate it signs, for
// the instance's names. ECDSA P-256 keys.
func generateCertificate(instance, namespace string, now time.Time) (map[string][]byte, error) {
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	caTemplate := &x509.Certificate{
		SerialNumber:          serial(),
		Subject:               pkix.Name{CommonName: fmt.Sprintf("%s.%s KiviDB CA", instance, namespace)},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(tlsCertValidity),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caKey.PublicKey, caKey)
	if err != nil {
		return nil, err
	}
	ca, err := x509.ParseCertificate(caDER)
	if err != nil {
		return nil, err
	}

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	template := &x509.Certificate{
		SerialNumber: serial(),
		Subject:      pkix.Name{CommonName: fmt.Sprintf("%s.%s.svc", masterServiceName(instance), namespace)},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(tlsCertValidity),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     certificateNames(instance, namespace),
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, ca, &key.PublicKey, caKey)
	if err != nil {
		return nil, err
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, err
	}
	return map[string][]byte{
		tlsCAKey:   pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}),
		tlsCertKey: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		tlsKeyKey:  pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}),
	}, nil
}

func serial() *big.Int {
	n, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return big.NewInt(time.Now().UnixNano())
	}
	return n
}

// engineConfigName is the KividbConfig of the instance.
func engineConfigName(instance string) string { return instance }

// engineConfigSpec is the KividbConfig the Instance needs (its engine
// settings and TLS), or nil when the operator's defaults do. The TLS
// listener serves the certificate without asking clients for one: no CA is
// handed to the engine (caKey empty), so it does not verify client
// certificates.
func engineConfigSpec(in *corev1alpha1.Instance) *kividbv1alpha1.KividbConfigSpec {
	directives := engineParameters(in).Configuration
	t := tlsOf(in)
	if t == nil && len(directives) == 0 {
		return nil
	}
	spec := &kividbv1alpha1.KividbConfigSpec{}
	if len(directives) > 0 {
		spec.Directives = directives
	}
	if t == nil {
		return spec
	}
	spec.TLS = &kividbv1alpha1.KividbTLSSpec{
		Enabled: true,
		Port:    tlsPort,
		CertSecretRef: kividbv1alpha1.TLSSecretRef{
			Name:    certificateSecret(in.Name, t),
			CertKey: tlsCertKey,
			KeyKey:  tlsKeyKey,
		},
	}
	return spec
}

// reconcileEngineConfig applies the KividbConfig and returns the reference
// for the cluster, or deletes it and returns nil when none is needed.
func reconcileEngineConfig(c *controller.Context) (*corev1.LocalObjectReference, error) {
	spec := engineConfigSpec(c.Instance())
	name := engineConfigName(c.Name())
	if spec == nil {
		// Delete a config left from before (TLS turned off, settings
		// removed). The check reads
		// the cache, so an Instance that never had one costs no API call.
		existing := &kividbv1alpha1.KividbConfig{}
		found, err := c.Exists(existing, name)
		if err != nil || !found {
			return nil, err
		}
		return nil, c.Delete(existing)
	}
	if err := c.Apply(&kividbv1alpha1.KividbConfig{ObjectMeta: c.ObjectMeta(name), Spec: *spec}); err != nil {
		return nil, err
	}
	return &corev1.LocalObjectReference{Name: name}, nil
}

// readCA returns the CA certificate of the instance's TLS Secret, or ""
// when it has none.
func readCA(c *controller.Context, t *definition.TLSParameters) (string, error) {
	secret := &corev1.Secret{}
	found, err := c.Exists(secret, certificateSecret(c.Name(), t))
	if err != nil || !found {
		return "", err
	}
	return string(secret.Data[tlsCAKey]), nil
}
