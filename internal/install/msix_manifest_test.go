package install

import (
	"encoding/xml"
	"os"
	"testing"
)

func TestMSIXUsesDefaultVirtualization(t *testing.T) {
	data, err := os.ReadFile("../../packaging/msix/AppxManifest.xml.in")
	if err != nil {
		t.Fatal(err)
	}
	var manifest struct {
		Capabilities []struct {
			Name string `xml:"Name,attr"`
		} `xml:"Capabilities>Capability"`
		Registry *string `xml:"Properties>RegistryWriteVirtualization"`
		Files    *string `xml:"Properties>FileSystemWriteVirtualization"`
	}
	if err := xml.Unmarshal(data, &manifest); err != nil {
		t.Fatal(err)
	}
	if len(manifest.Capabilities) != 1 || manifest.Capabilities[0].Name != "runFullTrust" || manifest.Registry != nil || manifest.Files != nil {
		t.Fatalf("unexpected MSIX settings: %+v", manifest)
	}
}
