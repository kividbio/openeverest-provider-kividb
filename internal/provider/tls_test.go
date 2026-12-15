package provider

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"strings"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/runtime"

	kividbv1alpha1 "github.com/kividbio/kividb-operator/api/v1alpha1"
	corev1alpha1 "github.com/openeverest/openeverest/v2/api/core/v1alpha1"

	"github.com/kividbio/openeverest-provider-kividb/definition/components"
	"github.com/kividbio/openeverest-provider-kividb/internal/common"
)

// withEngineParameters sets spec.components.engine.parameters.
func withEngineParameters(in *corev1alpha1.Instance, raw string) *corev1alpha1.Instance {
	engine := in.Spec.Components[common.ComponentEngine]
	engine.Parameters = &runtime.RawExtension{Raw: []byte(raw)}
	in.Spec.Components[common.ComponentEngine] = engine
	return in
}

func TestVariantImage(t *testing.T) {
	for _, tc := range []struct {
		image   string
		variant components.Variant
		want    string
	}{
		{"docker.io/kividb/kividb:v1.2.2", components.VariantStandard, "docker.io/kividb/kividb:v1.2.2"},
		{"docker.io/kividb/kividb:v1.2.2", "", "docker.io/kividb/kividb:v1.2.2"},
		{"docker.io/kividb/kividb:v1.2.2", components.VariantLua, "docker.io/kividb/kividb:v1.2.2-lua"},
		{"docker.io/kividb/kividb:v1.2.1", components.VariantTLS, "docker.io/kividb/kividb:v1.2.1-tls"},
		{"docker.io/kividb/kividb:v1.2.2", components.VariantFull, "docker.io/kividb/kividb:v1.2.2-full"},
		{"docker.io/kividb/kividb:v1.2.2-full", components.VariantFull, "docker.io/kividb/kividb:v1.2.2-full"},
		{"registry:5000/kividb", components.VariantLua, "registry:5000/kividb"},
		{"docker.io/kividb/kividb@sha256:abc", components.VariantLua, "docker.io/kividb/kividb@sha256:abc"},
	} {
		if got := variantImage(tc.image, tc.variant); got != tc.want {
			t.Errorf("variantImage(%q, %q) = %q, want %q", tc.image, tc.variant, got, tc.want)
		}
	}
	if operatorVariant(components.VariantFull) != kividbv1alpha1.VariantFull || operatorVariant("") != kividbv1alpha1.VariantStandard {
		t.Error("operatorVariant")
	}
}

func TestVariantOf(t *testing.T) {
	if v := variantOf(instance("db", nil, "1Gi")); v != components.VariantStandard {
		t.Errorf("default: got %q", v)
	}
	if v := variantOf(withEngineParameters(instance("db", nil, "1Gi"), `{"variant":"lua"}`)); v != components.VariantLua {
		t.Errorf("lua: got %q", v)
	}
}

func TestGenerateCertificate(t *testing.T) {
	data, err := generateCertificate("db", "ns", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tls.X509KeyPair(data[tlsCertKey], data[tlsKeyKey]); err != nil {
		t.Fatalf("certificate and key do not match: %v", err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(data[tlsCAKey]) {
		t.Fatal("ca.crt does not parse")
	}
	block, _ := pem.Decode(data[tlsCertKey])
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"db-master.ns.svc", "db-replicas.ns.svc.cluster.local", "db-0.db-headless.ns.svc", "localhost"} {
		if _, err := cert.Verify(x509.VerifyOptions{DNSName: name, Roots: roots}); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := cert.Verify(x509.VerifyOptions{DNSName: "other-master.ns.svc", Roots: roots}); err == nil {
		t.Error("another instance's name must not verify")
	}
}

func TestEngineConfigSpec(t *testing.T) {
	in := instance("db", nil, "1Gi")
	if engineConfigSpec(in) != nil {
		t.Error("no TLS: no KividbConfig")
	}
	withParameters(in, `{"tls":{"enabled":false}}`)
	if engineConfigSpec(in) != nil {
		t.Error("TLS off: no KividbConfig")
	}
	withParameters(in, `{"tls":{"enabled":true}}`)
	spec := engineConfigSpec(in)
	if spec == nil || spec.TLS == nil || !spec.TLS.Enabled || spec.TLS.Port != 6443 {
		t.Fatalf("TLS on: got %+v", spec)
	}
	ref := spec.TLS.CertSecretRef
	if ref.Name != "db-tls" || ref.CertKey != "tls.crt" || ref.KeyKey != "tls.key" || ref.CAKey != "" {
		t.Errorf("generated certificate, no client certificates asked: got %+v", ref)
	}
	withParameters(in, `{"tls":{"enabled":true,"certificateSecretName":"my-cert"}}`)
	if got := engineConfigSpec(in).TLS.CertSecretRef.Name; got != "my-cert" {
		t.Errorf("own certificate: got %q", got)
	}
}

func TestConnectionDetailsTLS(t *testing.T) {
	cd := connectionDetails("db", "ns", "pa55", 0)
	if cd.AdditionalProperties["scheme"] != "redis" {
		t.Errorf("plaintext scheme: got %q", cd.AdditionalProperties["scheme"])
	}
	withTLS(&cd, "pa55", "-----BEGIN CERTIFICATE-----")
	if cd.Port != "6443" || cd.URI != "rediss://default:pa55@db-master.ns.svc:6443" ||
		cd.AdditionalProperties["scheme"] != "rediss" || cd.AdditionalProperties["plaintextPort"] != "6380" ||
		cd.AdditionalProperties["tls"] != "true" || !strings.HasPrefix(cd.AdditionalProperties["ca.crt"], "-----BEGIN") {
		t.Errorf("TLS details: got %+v %v", cd, cd.AdditionalProperties)
	}
	cd = connectionDetails("db", "ns", "pa55", 0)
	withTLS(&cd, "pa55", "")
	if _, ok := cd.AdditionalProperties["ca.crt"]; ok {
		t.Error("no CA in the certificate Secret: no ca.crt key")
	}
}

func TestValidateTLS(t *testing.T) {
	tlsOn := `{"tls":{"enabled":true}}`
	for _, tc := range []struct {
		name    string
		in      *corev1alpha1.Instance
		wantErr string
	}{
		{"no tls", instance("db", nil, "1Gi"), ""},
		{"tls off on standard", withParameters(instance("db", nil, "1Gi"), `{"tls":{"enabled":false}}`), ""},
		{"tls on standard", withParameters(instance("db", nil, "1Gi"), tlsOn), "has no TLS listener"},
		{"tls on lua", withEngineParameters(withParameters(instance("db", nil, "1Gi"), tlsOn), `{"variant":"lua"}`), "has no TLS listener"},
		{"tls on tls", withEngineParameters(withParameters(instance("db", nil, "1Gi"), tlsOn), `{"variant":"tls"}`), ""},
		{"tls on full", withEngineParameters(withParameters(instance("db", nil, "1Gi"), tlsOn), `{"variant":"full"}`), ""},
		{"tls on sharded", withEngineParameters(withParameters(shardedInstance("db", nil, `{"shards":2}`), tlsOn), `{"variant":"tls"}`), "replicated Instances only"},
		{"bad secret name", withEngineParameters(withParameters(instance("db", nil, "1Gi"), `{"tls":{"enabled":true,"certificateSecretName":"Bad_Name"}}`), `{"variant":"tls"}`), "certificateSecretName"},
	} {
		errs := validateTLS(tc.in)
		switch {
		case tc.wantErr == "" && len(errs) != 0:
			t.Errorf("%s: want no error, got %v", tc.name, errs)
		case tc.wantErr != "" && (len(errs) == 0 || !strings.Contains(errs.ToAggregate().Error(), tc.wantErr)):
			t.Errorf("%s: want %q, got %v", tc.name, tc.wantErr, errs)
		}
	}
}
