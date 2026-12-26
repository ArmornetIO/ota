package cli_test

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ArmornetIO/ota"
	"github.com/ArmornetIO/ota/cli"
)

func TestOfferFromData(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "model.gguf")
	body := strings.Repeat("weights ", 1000)
	if err := os.WriteFile(file, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(root, "offer.json")
	offer := cli.Commands(nil)["offer"]
	if code := offer([]string{"-data", file, "-program", "armornet-qwen3-0.6b", "-version", "v1.2.0", "-out", out,
		"-url-template", "https://example.com/{tag}/{name}"}); code != 0 {
		t.Fatalf("data offer exit %d", code)
	}
	b, _ := os.ReadFile(out)
	o, err := ota.ParseOffer(b)
	if err != nil || len(o.Artifacts) != 1 {
		t.Fatalf("data offer = %+v, %v", o, err)
	}
	sum := sha256.Sum256([]byte(body))
	a := o.Artifacts[0]
	if a.OS != "any" || a.Arch != "any" || a.Size != int64(len(body)) || a.SHA256 != hex.EncodeToString(sum[:]) ||
		o.Version != "1.2.0" || a.URLs[0] != "https://example.com/v1.2.0/model.gguf" {
		t.Fatalf("artifact = %+v, offer %+v", a, o)
	}
	for name, args := range map[string][]string{
		"no program":     {"-data", file, "-version", "1.0.0", "-out", out},
		"no version":     {"-data", file, "-program", "p", "-out", out},
		"with checksums": {"-data", file, "-checksums", file, "-program", "p", "-version", "1.0.0", "-out", out},
		"missing file":   {"-data", filepath.Join(root, "absent"), "-program", "p", "-version", "1.0.0", "-out", out},
	} {
		if code := offer(args); code == 0 {
			t.Errorf("%s: want a failure", name)
		}
	}
}
