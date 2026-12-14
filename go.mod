module github.com/kividbio/openeverest-provider-kividb

go 1.27.1

require (
	github.com/kividbio/kividb-operator v0.7.1
	github.com/openeverest/openeverest/v2 v2.0.0-dev.2.0.20261125185706-a1ddf4732eeb
	k8s.io/api v0.37.2
	k8s.io/apimachinery v0.37.2
	sigs.k8s.io/controller-runtime v0.25.2
)

tool github.com/openeverest/provider-sdk

// go.sum is not committed: it needs `go mod tidy` on a machine that can run Go
// (nothing here has been compiled yet). The openeverest/v2 pseudo-version is
// the SDK template's; align it with the OpenEverest release you target.
