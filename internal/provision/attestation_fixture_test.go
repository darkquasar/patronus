package provision

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/json"
	"math/big"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/digitorus/timestamp"
	"github.com/secure-systems-lab/go-securesystemslib/dsse"
	protobundle "github.com/sigstore/protobuf-specs/gen/pb-go/bundle/v1"
	protocommon "github.com/sigstore/protobuf-specs/gen/pb-go/common/v1"
	protodsse "github.com/sigstore/protobuf-specs/gen/pb-go/dsse"
	"github.com/sigstore/sigstore-go/pkg/fulcio/certificate"
	"github.com/sigstore/sigstore-go/pkg/root"
	"github.com/sigstore/sigstore-go/pkg/testing/ca"
	"google.golang.org/protobuf/encoding/protojson"
)

// attestationFixture is a locally generated Sigstore instance: a root CA, a
// Fulcio intermediate and a TSA chain from sigstore-go's pkg/testing/ca, so
// verifier tests use real trust material and real signatures, never a fake
// verifier. Leaf certificates are minted here so they carry GitHub workflow
// identities (URI SAN plus Fulcio OIDs), which the virtual Sigstore's e-mail
// leaves do not.
type attestationFixture struct {
	rootCert      *x509.Certificate
	fulcioInter   *x509.Certificate
	fulcioKey     *ecdsa.PrivateKey
	tsaInter      *x509.Certificate
	tsaLeaf       *x509.Certificate
	tsaKey        *ecdsa.PrivateKey
	trustedRoot   []byte // sigstore trusted_root.json produced by the library
	now           time.Time
	pinned        time.Time
	horizon       time.Time
	trustMaterial []byte // the patronus trust document wrapping trustedRoot
}

// attestationIdentity is the publisher identity a minted leaf asserts.
type attestationIdentity struct {
	Repository string // owner/repo
	Workflow   string // .github/workflows/release.yml
	Ref        string // refs/tags/v1.0.0
	Issuer     string
}

const attestationFixtureIssuer = "https://token.actions.githubusercontent.com"

func attestationFixtureNew(t *testing.T) *attestationFixture {
	t.Helper()
	f := &attestationFixture{now: time.Now()}
	rootCert, rootKey, err := ca.GenerateRootCa()
	if err != nil {
		t.Fatal(err)
	}
	f.rootCert = rootCert
	f.fulcioInter, f.fulcioKey, err = ca.GenerateFulcioIntermediate(rootCert, rootKey)
	if err != nil {
		t.Fatal(err)
	}
	tsaInter, tsaInterKey, err := ca.GenerateTSAIntermediate(rootCert, rootKey)
	if err != nil {
		t.Fatal(err)
	}
	f.tsaInter = tsaInter
	f.tsaKey, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	f.tsaLeaf, err = ca.GenerateTSALeafCert(f.now.Add(-5*time.Minute), f.tsaKey, tsaInter, tsaInterKey)
	if err != nil {
		t.Fatal(err)
	}
	fulcio := &root.FulcioCertificateAuthority{
		Root: rootCert, Intermediates: []*x509.Certificate{f.fulcioInter},
		ValidityPeriodStart: f.now.Add(-5 * time.Hour), ValidityPeriodEnd: f.now.Add(time.Hour),
		URI: "https://fulcio.fixture.invalid",
	}
	tsa := &root.SigstoreTimestampingAuthority{
		Root: rootCert, Intermediates: []*x509.Certificate{tsaInter}, Leaf: f.tsaLeaf,
		ValidityPeriodStart: f.now.Add(-5 * time.Hour), ValidityPeriodEnd: f.now.Add(time.Hour),
		URI: "https://tsa.fixture.invalid",
	}
	tr, err := root.NewTrustedRoot(root.TrustedRootMediaType01, []root.CertificateAuthority{fulcio}, nil, []root.TimestampingAuthority{tsa}, nil)
	if err != nil {
		t.Fatal(err)
	}
	f.trustedRoot, err = tr.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	f.pinned = f.now.Add(-24 * time.Hour)
	f.horizon = f.now.Add(30 * 24 * time.Hour)
	f.trustMaterial = f.trustDocument(t, f.pinned, f.horizon)
	return f
}

// trustDocument wraps the trusted root in the patronus trust-material document
// with the given pin date and horizon.
func (f *attestationFixture) trustDocument(t *testing.T, pinned, horizon time.Time) []byte {
	t.Helper()
	doc, err := json.Marshal(map[string]any{
		"schemaVersion": 1,
		"pinned":        pinned.UTC().Format(time.RFC3339),
		"horizon":       horizon.UTC().Format(time.RFC3339),
		"source":        "attestationFixture (invented, test only)",
		"trustedRoot":   json.RawMessage(f.trustedRoot),
	})
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func attestationFixtureDERString(t *testing.T, s string) []byte {
	t.Helper()
	b, err := asn1.MarshalWithParams(s, "utf8")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// leaf mints a Fulcio-style signing certificate for a GitHub Actions workflow
// identity: URI SAN https://github.com/<repo>/<workflow>@<ref>, issuer OID
// (v2), source repository URI and owner URI, signed by the fixture's Fulcio
// intermediate.
func (f *attestationFixture) leaf(t *testing.T, id attestationIdentity) (*x509.Certificate, *ecdsa.PrivateKey) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	owner, _, _ := strings.Cut(id.Repository, "/")
	san, err := url.Parse("https://github.com/" + id.Repository + "/" + id.Workflow + "@" + id.Ref)
	if err != nil {
		t.Fatal(err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 62))
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		URIs:         []*url.URL{san},
		NotBefore:    f.now.Add(-time.Minute),
		NotAfter:     f.now.Add(10 * time.Minute),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageCodeSigning},
		ExtraExtensions: []pkix.Extension{
			{Id: certificate.OIDIssuerV2, Value: attestationFixtureDERString(t, id.Issuer)},
			{Id: certificate.OIDSourceRepositoryURI, Value: attestationFixtureDERString(t, "https://github.com/"+id.Repository)},
			{Id: certificate.OIDSourceRepositoryOwnerURI, Value: attestationFixtureDERString(t, "https://github.com/"+owner)},
			{Id: certificate.OIDSourceRepositoryRef, Value: attestationFixtureDERString(t, id.Ref)},
			{Id: certificate.OIDBuildTrigger, Value: attestationFixtureDERString(t, "release")},
		},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, f.fulcioInter, &key.PublicKey, f.fulcioKey)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return cert, key
}

// statement is an in-toto v1 statement whose subject carries the artifact's
// sha256 digest (the GitHub artifact-attestation shape, invented predicate).
func attestationFixtureStatement(t *testing.T, artifact []byte) []byte {
	t.Helper()
	sum := sha256.Sum256(artifact)
	b, err := json.Marshal(map[string]any{
		"_type":         "https://in-toto.io/Statement/v1",
		"subject":       []map[string]any{{"name": "fixture-artifact", "digest": map[string]string{"sha256": hexString(sum[:])}}},
		"predicateType": "https://slsa.dev/provenance/v1",
		"predicate":     map[string]any{"buildDefinition": map[string]any{"buildType": "fixture"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func hexString(b []byte) string {
	const digits = "0123456789abcdef"
	out := make([]byte, 2*len(b))
	for i, c := range b {
		out[2*i], out[2*i+1] = digits[c>>4], digits[c&15]
	}
	return string(out)
}

// bundle signs a statement over artifact under the identity and returns the
// Sigstore bundle JSON (v0.3: certificate, DSSE envelope, one RFC 3161 signed
// timestamp from the fixture TSA).
func (f *attestationFixture) bundle(t *testing.T, artifact []byte, id attestationIdentity) []byte {
	t.Helper()
	return f.bundleWithStatement(t, attestationFixtureStatement(t, artifact), id)
}

func (f *attestationFixture) bundleWithStatement(t *testing.T, statement []byte, id attestationIdentity) []byte {
	t.Helper()
	leaf, key := f.leaf(t, id)
	const payloadType = "application/vnd.in-toto+json"
	pae := dsse.PAE(payloadType, statement)
	digest := sha256.Sum256(pae)
	sig, err := ecdsa.SignASN1(rand.Reader, key, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	tsr := f.timestamp(t, sig)
	pb := &protobundle.Bundle{
		MediaType: "application/vnd.dev.sigstore.bundle.v0.3+json",
		VerificationMaterial: &protobundle.VerificationMaterial{
			Content: &protobundle.VerificationMaterial_Certificate{Certificate: &protocommon.X509Certificate{RawBytes: leaf.Raw}},
			TimestampVerificationData: &protobundle.TimestampVerificationData{
				Rfc3161Timestamps: []*protocommon.RFC3161SignedTimestamp{{SignedTimestamp: tsr}},
			},
		},
		Content: &protobundle.Bundle_DsseEnvelope{DsseEnvelope: &protodsse.Envelope{
			Payload:     statement,
			PayloadType: payloadType,
			Signatures:  []*protodsse.Signature{{Sig: sig}},
		}},
	}
	out, err := protojson.Marshal(pb)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// timestamp answers an RFC 3161 request over the signature bytes with the
// fixture TSA leaf, the way sigstore-go's virtual TSA does.
func (f *attestationFixture) timestamp(t *testing.T, sig []byte) []byte {
	t.Helper()
	tsq, err := timestamp.CreateRequest(bytesReader(sig), &timestamp.RequestOptions{Hash: crypto.SHA256})
	if err != nil {
		t.Fatal(err)
	}
	req, err := timestamp.ParseRequest(tsq)
	if err != nil {
		t.Fatal(err)
	}
	ts := timestamp.Timestamp{
		HashAlgorithm:   req.HashAlgorithm,
		HashedMessage:   req.HashedMessage,
		Time:            f.now,
		Policy:          asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 57264, 2},
		ExtraExtensions: req.Extensions,
	}
	tsr, err := ts.CreateResponseWithOpts(f.tsaLeaf, f.tsaKey, crypto.SHA256)
	if err != nil {
		t.Fatal(err)
	}
	return tsr
}
