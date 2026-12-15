package provider

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"k8s.io/apimachinery/pkg/util/validation/field"

	corev1alpha1 "github.com/openeverest/openeverest/v2/api/core/v1alpha1"

	"github.com/kividbio/openeverest-provider-kividb/internal/common"
)

// maxConfigValue bounds one setting's value.
const maxConfigValue = 1024

// configName is one kividb.conf directive name, as the config file reads it.
var configName = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]*$`)

// Engine settings that spec.components.engine.parameters.configuration may
// not set, with the reason given back. The operator or the provider set
// them, or they would let the config file run code or hide commands the
// operator's agent uses.
var reservedSettings = map[string]string{
	"port":           "the operator sets the client port",
	"bind":           "the operator sets the listen address; reachability is set with spec.components.engine.service",
	"protected-mode": "the operator sets the listen address; reachability is set with spec.components.engine.service",
	"replicaof":      "the operator sets up replication",
	"slaveof":        "the operator sets up replication",
	"aclfile":        "users and passwords are managed by the provider (the <name>-password Secret)",
	"requirepass":    "users and passwords are managed by the provider (the <name>-password Secret)",
	"masterauth":     "users and passwords are managed by the provider (the <name>-password Secret)",
	"masteruser":     "users and passwords are managed by the provider (the <name>-password Secret)",
	"user":           "users and passwords are managed by the provider (the <name>-password Secret)",
	"dir":            "the operator places the data on the Instance's volume",
	"dbfilename":     "the operator places the data on the Instance's volume",
	"appendfilename": "the operator places the data on the Instance's volume",
	"appenddirname":  "the operator places the data on the Instance's volume",
	"unixsocket":     "the operator runs the engine; only its TCP listeners are used",
	"unixsocketperm": "the operator runs the engine; only its TCP listeners are used",
	"daemonize":      "the operator runs the engine in the foreground",
	"supervised":     "the operator runs the engine in the foreground",
	"pidfile":        "the operator runs the engine in the foreground",
	"logfile":        "the engine logs to the pod's output",
	"include":        "the configuration is these settings only; files on the pod are not read",
	"loadmodule":     "loading code into the engine is not offered",
	"rename-command": "the operator's agent relies on the commands by their names",

	"enable-debug-command":     "commands that change the engine's internals are not offered",
	"enable-module-command":    "loading code into the engine is not offered",
	"enable-protected-configs": "settings protected from CONFIG SET stay protected",
}

// reservedPrefixes are families of settings with the same treatment.
var reservedPrefixes = []struct{ prefix, reason string }{
	{"tls-", "TLS is set with spec.parameters.tls"},
	{"cluster-", "the operator runs cluster mode for a sharded Instance (spec.topology)"},
}

// reservedReason is why a setting may not be set, or "".
func reservedReason(name string) string {
	if r, ok := reservedSettings[name]; ok {
		return r
	}
	for _, p := range reservedPrefixes {
		if strings.HasPrefix(name, p.prefix) {
			return p.reason
		}
	}
	return ""
}

// validateConfiguration checks spec.components.engine.parameters.configuration.
func validateConfiguration(in *corev1alpha1.Instance) field.ErrorList {
	conf := engineParameters(in).Configuration
	if len(conf) == 0 {
		return nil
	}
	path := componentsPath.Key(common.ComponentEngine).Child("parameters", "configuration")
	names := make([]string, 0, len(conf))
	for k := range conf {
		names = append(names, k)
	}
	sort.Strings(names)
	var errs field.ErrorList
	for _, name := range names {
		value := conf[name]
		p := path.Key(name)
		if !configName.MatchString(name) {
			errs = append(errs, field.Invalid(p, name,
				"a setting is one kividb.conf directive name: lower case letters, digits, '-' and '.', as in maxmemory-policy"))
			continue
		}
		if reason := reservedReason(name); reason != "" {
			errs = append(errs, field.Forbidden(p, fmt.Sprintf("%s cannot be set here: %s", name, reason)))
			continue
		}
		if strings.ContainsAny(value, "\r\n") {
			errs = append(errs, field.Invalid(p, value, "a value is one line: no line breaks"))
		}
		if len(value) > maxConfigValue {
			errs = append(errs, field.TooLong(p, value, maxConfigValue))
		}
	}
	return errs
}
