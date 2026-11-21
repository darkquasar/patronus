package packagebundle

import (
	"bytes"
	"strings"
	"testing"
)

func TestDecodeVerifiedAcceptsTheArchiveOwnIdentity(t *testing.T) {
	data := zipTar(t, rawTar(t, fixture(t)))
	b, err := DecodeVerified(bytes.NewReader(data), DefaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	if b.Metadata.Identity != testIdentity() {
		t.Fatalf("identity = %+v", b.Metadata.Identity)
	}
	if len(b.Files) != 2 || b.Files[1].Path != "install.sh" || b.Files[1].Mode != 0755 {
		t.Fatalf("files = %+v", b.Files)
	}
	// The identity-checked decoder still refuses a different expected identity.
	other := testIdentity()
	other.Arch = "arm64"
	if _, err := Decode(bytes.NewReader(data), other, DefaultLimits); err == nil || !strings.Contains(err.Error(), "identity") {
		t.Fatalf("Decode with another identity = %v", err)
	}
}

func TestDecodeVerifiedStillVerifiesInventory(t *testing.T) {
	members := fixture(t)
	members[1].data = []byte("echo altered\n")
	if _, err := DecodeVerified(bytes.NewReader(zipTar(t, rawTar(t, members))), DefaultLimits); err == nil || !strings.Contains(err.Error(), "digest") {
		t.Fatalf("altered payload accepted: %v", err)
	}
	if _, err := DecodeVerified(bytes.NewReader(zipTar(t, rawTar(t, fixture(t)[1:]))), DefaultLimits); err == nil || !strings.Contains(err.Error(), "package.json") {
		t.Fatalf("missing package.json accepted: %v", err)
	}
}
