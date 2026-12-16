package provider

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// The OpenEverest UI reads the generated files below. Two shapes it cannot
// show are kept out of them here.

// A quantity field takes a number in its unit (defaultValue: 10, unit: Gi); a
// quantity string as the default (10Gi) leaves the number input blank.
func TestQuantityDefaultsAreNumbers(t *testing.T) {
	spec, err := os.ReadFile("../../charts/provider-kividb/generated/provider-spec.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if bad := regexp.MustCompile(`defaultValue: *"?[0-9.]+[A-Za-z]+"?`).FindAllString(string(spec), -1); len(bad) != 0 {
		t.Fatalf("quantity defaults must be numbers with a unit field, found %v", bad)
	}
	if n := strings.Count(string(spec), "unit: Gi"); n != 4 {
		t.Fatalf("want memory and disk with unit Gi in both topologies (4), got %d", n)
	}
}

// The snapshot class takes no parameters. A uiSchema section with no
// components is shown by the UI as an invalid schema in the backup dialogs, so
// the class ships none.
func TestSnapshotClassHasNoEmptyUISchema(t *testing.T) {
	class, err := os.ReadFile("../../charts/provider-kividb/generated/backupclasses/kividb-snapshot.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(class), "uiSchema") {
		t.Fatal("kividb-snapshot declares no parameters, so it must ship no uiSchema")
	}
}
