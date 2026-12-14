package provider

import (
	"crypto/rand"
	"fmt"
	"math/big"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	kividbv1alpha1 "github.com/kividbio/kividb-operator/api/v1alpha1"
	"github.com/openeverest/openeverest/v2/provider-runtime/controller"
)

const (
	// passwordSecretSuffix is appended to the Instance name to form the Secret
	// that holds the generated password of the default user. It must differ
	// from "-auth": the kividb-operator owns a Secret named <cluster>-auth
	// (the hashed ACL file).
	passwordSecretSuffix = "-password"

	// passwordSecretKey is the key of the password in that Secret.
	passwordSecretKey = "password"

	// defaultUsername is the KiviDB user clients authenticate as. The operator
	// applies spec.requirePassSecretRef of the KividbAclConfig to it.
	defaultUsername = "default"

	// passwordLength is the number of characters in the generated password.
	passwordLength = 32

	// passwordCharset avoids URI reserved characters, so the password can be
	// embedded in a connection URI without escaping.
	passwordCharset = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
)

// passwordSecretName returns the name of the password Secret of an Instance.
func passwordSecretName(instance string) string {
	return instance + passwordSecretSuffix
}

// ensureAuth makes sure the default user has a password, and that the
// operator is told to require it. An existing Secret is left untouched so the
// password stays stable across reconciles.
func ensureAuth(c *controller.Context) error {
	name := passwordSecretName(c.Name())

	exists, err := c.Exists(&corev1.Secret{}, name)
	if err != nil {
		return err
	}
	if !exists {
		password, err := generatePassword(passwordLength)
		if err != nil {
			return fmt.Errorf("generating password: %w", err)
		}
		secret := &corev1.Secret{
			ObjectMeta: c.ObjectMeta(name),
			Type:       corev1.SecretTypeOpaque,
			Data:       map[string][]byte{passwordSecretKey: []byte(password)},
		}
		if err := c.Apply(secret); err != nil {
			return err
		}
	}

	return c.Apply(buildACLConfig(c.Name(), c.ObjectMeta(c.Name())))
}

// buildACLConfig returns the KividbAclConfig that makes the default user
// require the generated password. The Instance and the config share a name.
func buildACLConfig(instance string, meta metav1.ObjectMeta) *kividbv1alpha1.KividbAclConfig {
	return &kividbv1alpha1.KividbAclConfig{
		ObjectMeta: meta,
		Spec: kividbv1alpha1.KividbAclConfigSpec{
			RequirePassSecretRef: &kividbv1alpha1.SecretKeyRef{
				Name: passwordSecretName(instance),
				Key:  passwordSecretKey,
			},
		},
	}
}

// readPassword returns the default user's password from the Instance's
// password Secret.
func readPassword(c *controller.Context) (string, error) {
	secret := &corev1.Secret{}
	if err := c.Get(secret, passwordSecretName(c.Name())); err != nil {
		return "", err
	}
	password := secret.Data[passwordSecretKey]
	if len(password) == 0 {
		return "", fmt.Errorf("secret %q is missing key %q", passwordSecretName(c.Name()), passwordSecretKey)
	}
	return string(password), nil
}

// generatePassword returns a cryptographically random password of the given
// length drawn from passwordCharset.
func generatePassword(length int) (string, error) {
	buf := make([]byte, length)
	limit := big.NewInt(int64(len(passwordCharset)))
	for i := range buf {
		n, err := rand.Int(rand.Reader, limit)
		if err != nil {
			return "", err
		}
		buf[i] = passwordCharset[n.Int64()]
	}
	return string(buf), nil
}
