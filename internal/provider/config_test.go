package provider

import (
	"strings"
	"testing"
)

func TestValidateConfiguration(t *testing.T) {
	ok := withEngineParameters(instance("db", nil, "1Gi"), `{"configuration":{"maxmemory":"100mb","maxmemory-policy":"allkeys-lru","notify-keyspace-events":"Ex"}}`)
	if errs := validateConfiguration(ok); len(errs) != 0 {
		t.Errorf("ordinary settings: got %v", errs)
	}
	cases := map[string]string{
		`{"configuration":{"requirepass":"x"}}`:                                           "users and passwords are managed by the provider",
		`{"configuration":{"tls-port":"6444"}}`:                                           "spec.parameters.tls",
		`{"configuration":{"cluster-enabled":"yes"}}`:                                     "cluster mode",
		`{"configuration":{"port":"7000"}}`:                                               "client port",
		`{"configuration":{"loadmodule":"/x.so"}}`:                                        "loading code",
		`{"configuration":{"rename-command":"KEYS x"}}`:                                   "agent relies",
		`{"configuration":{"MaxMemory":"1gb"}}`:                                           "lower case",
		`{"configuration":{"maxmemory 1gb":"x"}}`:                                         "lower case",
		`{"configuration":{"maxmemory":"1gb\nport 7000"}}`:                                "no line breaks",
		`{"configuration":{"maxmemory":"` + strings.Repeat("9", maxConfigValue+1) + `"}}`: "Too long",
	}
	for params, want := range cases {
		errs := validateConfiguration(withEngineParameters(instance("db", nil, "1Gi"), params))
		if len(errs) != 1 || !strings.Contains(errs[0].Error(), want) ||
			!strings.HasPrefix(errs[0].Field, "spec.components[engine].parameters.configuration[") {
			t.Errorf("%.60s: want one error with %q, got %v", params, want, errs)
		}
	}
}

func TestEngineConfigSpecDirectives(t *testing.T) {
	if spec := engineConfigSpec(instance("db", nil, "1Gi")); spec != nil {
		t.Errorf("no settings, no TLS: want no KividbConfig, got %+v", spec)
	}
	in := withEngineParameters(instance("db", nil, "1Gi"), `{"configuration":{"maxmemory":"100mb"}}`)
	spec := engineConfigSpec(in)
	if spec == nil || spec.Directives["maxmemory"] != "100mb" || spec.TLS != nil {
		t.Fatalf("settings only: got %+v", spec)
	}
	in = withEngineParameters(instance("db", nil, "1Gi"), `{"variant":"tls","configuration":{"maxmemory":"100mb"}}`)
	withParameters(in, `{"tls":{"enabled":true}}`)
	spec = engineConfigSpec(in)
	if spec == nil || spec.Directives["maxmemory"] != "100mb" || spec.TLS == nil || !spec.TLS.Enabled {
		t.Fatalf("settings and TLS: got %+v", spec)
	}
}
