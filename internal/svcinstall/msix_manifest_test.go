package svcinstall

import (
	"encoding/xml"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMSIXManifestTemplateDeclaresDefaultDisabledStartupTask(t *testing.T) {
	manifestPath := filepath.Join("..", "..", "packaging", "msix", "AppxManifest.xml.in")
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)

	var pkg struct {
		XMLName             xml.Name `xml:"Package"`
		IgnorableNamespaces string   `xml:"IgnorableNamespaces,attr"`
		Dependencies        struct {
			TargetDeviceFamily []struct {
				Name             string `xml:"Name,attr"`
				MinVersion       string `xml:"MinVersion,attr"`
				MaxVersionTested string `xml:"MaxVersionTested,attr"`
			} `xml:"TargetDeviceFamily"`
		} `xml:"Dependencies"`
		Applications struct {
			Application []struct {
				ID         string `xml:"Id,attr"`
				Executable string `xml:"Executable,attr"`
				EntryPoint string `xml:"EntryPoint,attr"`
				Extensions struct {
					Items []struct {
						XMLName    xml.Name
						Category   string `xml:"Category,attr"`
						Executable string `xml:"Executable,attr"`
						EntryPoint string `xml:"EntryPoint,attr"`
						Parameters string `xml:"http://schemas.microsoft.com/appx/manifest/uap/windows10/10 Parameters,attr"`
						Alias      *struct {
							ExecutionAlias struct {
								Alias string `xml:"Alias,attr"`
							} `xml:"ExecutionAlias"`
						} `xml:"AppExecutionAlias"`
						StartupTask *struct {
							TaskID      string `xml:"TaskId,attr"`
							Enabled     string `xml:"Enabled,attr"`
							DisplayName string `xml:"DisplayName,attr"`
						} `xml:"StartupTask"`
					} `xml:",any"`
				} `xml:"Extensions"`
			} `xml:"Application"`
		} `xml:"Applications"`
		Capabilities struct {
			Items []struct {
				XMLName xml.Name
				Name    string `xml:"Name,attr"`
			} `xml:",any"`
		} `xml:"Capabilities"`
	}
	if err := xml.Unmarshal(raw, &pkg); err != nil {
		t.Fatalf("manifest XML parse failed: %v", err)
	}

	if !strings.Contains(text, `xmlns:uap10="http://schemas.microsoft.com/appx/manifest/uap/windows10/10"`) {
		t.Fatal("manifest missing uap10 namespace")
	}
	if !strings.Contains(" "+pkg.IgnorableNamespaces+" ", " uap10 ") {
		t.Fatalf("IgnorableNamespaces=%q missing uap10", pkg.IgnorableNamespaces)
	}
	if len(pkg.Dependencies.TargetDeviceFamily) != 1 || pkg.Dependencies.TargetDeviceFamily[0].MinVersion != "10.0.19041.0" {
		t.Fatalf("unexpected TargetDeviceFamily: %+v", pkg.Dependencies.TargetDeviceFamily)
	}
	if len(pkg.Capabilities.Items) != 1 || pkg.Capabilities.Items[0].Name != "runFullTrust" {
		t.Fatalf("unexpected capabilities: %+v", pkg.Capabilities.Items)
	}
	if len(pkg.Applications.Application) != 1 {
		t.Fatalf("unexpected applications count: %d", len(pkg.Applications.Application))
	}
	app := pkg.Applications.Application[0]
	if app.ID != "Kander" || app.Executable != "kander.exe" || app.EntryPoint != "Windows.FullTrustApplication" {
		t.Fatalf("unexpected application entry: %+v", app)
	}

	var sawAlias, sawStartup bool
	for _, ext := range app.Extensions.Items {
		switch ext.Category {
		case "windows.appExecutionAlias":
			sawAlias = true
			if ext.Alias == nil || ext.Alias.ExecutionAlias.Alias != "@EXECUTION_ALIAS@" {
				t.Fatalf("unexpected execution alias extension: %+v", ext)
			}
		case "windows.startupTask":
			sawStartup = true
			if ext.Executable != "kander.exe" || ext.EntryPoint != "Windows.FullTrustApplication" {
				t.Fatalf("unexpected startupTask extension target: %+v", ext)
			}
			if ext.Parameters != strings.Join(MSIXStartupArguments(), " ") {
				t.Fatalf("startupTask uap10:Parameters=%q want %q", ext.Parameters, strings.Join(MSIXStartupArguments(), " "))
			}
			if ext.StartupTask == nil || ext.StartupTask.TaskID != MSIXStartupTaskID || ext.StartupTask.Enabled != "false" {
				t.Fatalf("unexpected StartupTask element: %+v", ext.StartupTask)
			}
		}
	}
	if !sawAlias || !sawStartup {
		t.Fatalf("missing required extensions: alias=%v startup=%v", sawAlias, sawStartup)
	}

	scriptPath := filepath.Join("..", "..", "packaging", "msix", "build-msix.ps1")
	scriptBytes, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatal(err)
	}
	script := string(scriptBytes)
	for _, want := range []string{"EXECUTION_ALIAS", "kander-localtest.exe", "kander.exe", "amd64 arm64"} {
		if !strings.Contains(script, want) {
			t.Fatalf("build-msix.ps1 missing %q", want)
		}
	}
}
