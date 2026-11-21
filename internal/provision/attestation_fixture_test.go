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
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/digitorus/timestamp"
	ct "github.com/google/certificate-transparency-go"
	cttls "github.com/google/certificate-transparency-go/tls"
	ctx509 "github.com/google/certificate-transparency-go/x509"
	ctx509util "github.com/google/certificate-transparency-go/x509util"
	"github.com/secure-systems-lab/go-securesystemslib/dsse"
	protobundle "github.com/sigstore/protobuf-specs/gen/pb-go/bundle/v1"
	protocommon "github.com/sigstore/protobuf-specs/gen/pb-go/common/v1"
	protodsse "github.com/sigstore/protobuf-specs/gen/pb-go/dsse"
	protorekor "github.com/sigstore/protobuf-specs/gen/pb-go/rekor/v1"
	"github.com/sigstore/sigstore-go/pkg/fulcio/certificate"
	"github.com/sigstore/sigstore-go/pkg/root"
	"github.com/sigstore/sigstore-go/pkg/testing/ca"
	"github.com/sigstore/sigstore-go/pkg/tlog"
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
	policy        string // the evidence policy the trust document declares
	trustMaterial []byte // the patronus trust document wrapping trustedRoot

	// Public Good shape (policy "public-good"): a local Rekor from the
	// library's virtual Sigstore (its key signs the inclusion promises) and a
	// local CT log whose key signs the SCT embedded in every leaf.
	rekor *ca.VirtualSigstore
	ctKey *ecdsa.PrivateKey
}

// attestationIdentity is the publisher identity a minted leaf asserts.
type attestationIdentity struct {
	Repository string // owner/repo
	Workflow   string // .github/workflows/release.yml
	Ref        string // refs/tags/v1.0.0
	Issuer     string
}

const attestationFixtureIssuer = "https://token.actions.githubusercontent.com"

// attestationFixtureNew is the timestamp-authority shape: Fulcio plus a TSA,
// no transparency logs, policy "timestamp-authority".
func attestationFixtureNew(t *testing.T) *attestationFixture {
	t.Helper()
	return attestationFixtureBuild(t, false)
}

// attestationFixturePublicGood mirrors the production root's shape: Fulcio,
// a Rekor log, a CT log and a TSA, policy "public-good", so the production
// evidence policy (log inclusion, observer timestamp, SCT) runs against real
// local cryptography.
func attestationFixturePublicGood(t *testing.T) *attestationFixture {
	t.Helper()
	return attestationFixtureBuild(t, true)
}

func attestationFixtureBuild(t *testing.T, publicGood bool) *attestationFixture {
	t.Helper()
	f := &attestationFixture{now: time.Now(), policy: "timestamp-authority"}
	if publicGood {
		f.policy = "public-good"
		var err error
		if f.rekor, err = ca.NewVirtualSigstore(); err != nil {
			t.Fatal(err)
		}
		if f.ctKey, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader); err != nil {
			t.Fatal(err)
		}
	}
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
	f.trustedRoot = f.trustedRootJSON(t, f.fulcioCA(t), f.tsaAuthority(t), f.now.Add(time.Hour))
	f.pinned = f.now.Add(-24 * time.Hour)
	f.horizon = f.now.Add(30 * 24 * time.Hour)
	f.trustMaterial = f.trustDocument(t, f.pinned, f.horizon)
	return f
}

func (f *attestationFixture) fulcioCA(t *testing.T) *root.FulcioCertificateAuthority {
	t.Helper()
	return &root.FulcioCertificateAuthority{
		Root: f.rootCert, Intermediates: []*x509.Certificate{f.fulcioInter},
		ValidityPeriodStart: f.now.Add(-5 * time.Hour), ValidityPeriodEnd: f.now.Add(time.Hour),
		URI: "https://fulcio.fixture.invalid",
	}
}

func (f *attestationFixture) tsaAuthority(t *testing.T) *root.SigstoreTimestampingAuthority {
	t.Helper()
	return &root.SigstoreTimestampingAuthority{
		Root: f.rootCert, Intermediates: []*x509.Certificate{f.tsaInter}, Leaf: f.tsaLeaf,
		ValidityPeriodStart: f.now.Add(-5 * time.Hour), ValidityPeriodEnd: f.now.Add(time.Hour),
		URI: "https://tsa.fixture.invalid",
	}
}

// trustedRootJSON builds the Sigstore trusted root for the fixture: the
// Fulcio CA and TSA always, plus the local Rekor and CT logs for the Public
// Good shape. rekorValidUntil ends the Rekor key's validity (an "expired key"
// root is the same document with an end in the past).
func (f *attestationFixture) trustedRootJSON(t *testing.T, fulcio *root.FulcioCertificateAuthority, tsa *root.SigstoreTimestampingAuthority, rekorValidUntil time.Time) []byte {
	t.Helper()
	var rekorLogs, ctLogs map[string]*root.TransparencyLog
	if f.rekor != nil {
		// The virtual Sigstore keys its logs by hex ID and stores the hex text
		// as the ID bytes; the JSON document carries raw key-ID bytes, so the
		// map is rebuilt with raw IDs before marshalling.
		rekorLogs = map[string]*root.TransparencyLog{}
		for id, tl := range f.rekor.RekorLogs() {
			raw, err := hex.DecodeString(id)
			if err != nil {
				t.Fatal(err)
			}
			tl.ID, tl.ValidityPeriodStart, tl.ValidityPeriodEnd = raw, f.now.Add(-5*time.Hour), rekorValidUntil // BaseURL stays the helper's checkpoint origin
			rekorLogs[id] = tl
		}
		ctID := attestationFixtureLogID(t, f.ctKey.Public())
		ctLogs = map[string]*root.TransparencyLog{hex.EncodeToString(ctID[:]): {
			BaseURL: "https://ct.fixture.invalid", ID: ctID[:],
			ValidityPeriodStart: f.now.Add(-5 * time.Hour), ValidityPeriodEnd: f.now.Add(time.Hour),
			HashFunc: crypto.SHA256, PublicKey: f.ctKey.Public(),
		}}
	}
	tr, err := root.NewTrustedRoot(root.TrustedRootMediaType01, []root.CertificateAuthority{fulcio}, ctLogs, []root.TimestampingAuthority{tsa}, rekorLogs)
	if err != nil {
		t.Fatal(err)
	}
	out, err := tr.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// attestationFixtureLogID is the Sigstore log ID: SHA-256 over the DER public key.
func attestationFixtureLogID(t *testing.T, pub crypto.PublicKey) [32]byte {
	t.Helper()
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return sha256.Sum256(der)
}

// trustDocument wraps the trusted root in the patronus trust-material document
// with the given pin date and horizon and the fixture's declared policy.
func (f *attestationFixture) trustDocument(t *testing.T, pinned, horizon time.Time) []byte {
	t.Helper()
	return attestationFixtureDocument(t, pinned, horizon, f.policy, f.trustedRoot)
}

// attestationFixtureDocument renders a trust document over any trusted root
// with an explicit policy, so tests can pair a policy with a root that lacks
// the keys it needs.
func attestationFixtureDocument(t *testing.T, pinned, horizon time.Time, policy string, trustedRoot []byte) []byte {
	t.Helper()
	doc, err := json.Marshal(map[string]any{
		"schemaVersion": 2,
		"pinned":        pinned.UTC().Format(time.RFC3339),
		"horizon":       horizon.UTC().Format(time.RFC3339),
		"policy":        policy,
		"source": map[string]string{
			"module":  "invented/attestation-fixture",
			"version": "v0.0.0-test",
			"file":    "attestation_fixture_test.go",
			"sha256":  "sha256:" + strings.Repeat("ab", 32),
		},
		"validity":    "invented fixture material; horizon 30 days from the pin date",
		"trustedRoot": json.RawMessage(trustedRoot),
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
// intermediate. In the Public Good shape the leaf embeds an SCT from the
// fixture CT log.
func (f *attestationFixture) leaf(t *testing.T, id attestationIdentity) (*x509.Certificate, *ecdsa.PrivateKey) {
	t.Helper()
	return f.leafWith(t, id, f.ctKey != nil)
}

func (f *attestationFixture) leafWith(t *testing.T, id attestationIdentity, embedSCT bool) (*x509.Certificate, *ecdsa.PrivateKey) {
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
	if embedSCT {
		// The precertificate is the same template without the SCT list; the
		// CT log signs over its TBS and the issuer key hash, as Fulcio's CT log
		// does, and the final certificate carries the SCT list extension.
		preDER, err := x509.CreateCertificate(rand.Reader, tmpl, f.fulcioInter, &key.PublicKey, f.fulcioKey)
		if err != nil {
			t.Fatal(err)
		}
		pre, err := x509.ParseCertificate(preDER)
		if err != nil {
			t.Fatal(err)
		}
		tmpl.ExtraExtensions = append(tmpl.ExtraExtensions, f.sctExtension(t, pre))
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

// sctExtension signs a precertificate SCT with the fixture CT log key and
// returns the X.509 SCT list extension to embed in the final certificate.
func (f *attestationFixture) sctExtension(t *testing.T, pre *x509.Certificate) pkix.Extension {
	t.Helper()
	logID := attestationFixtureLogID(t, f.ctKey.Public())
	ts := uint64(f.now.UnixMilli())
	entry := ct.LogEntry{Leaf: ct.MerkleTreeLeaf{
		Version: ct.V1, LeafType: ct.TimestampedEntryLeafType,
		TimestampedEntry: &ct.TimestampedEntry{
			Timestamp: ts, EntryType: ct.PrecertLogEntryType,
			PrecertEntry: &ct.PreCert{IssuerKeyHash: sha256.Sum256(f.fulcioInter.RawSubjectPublicKeyInfo), TBSCertificate: pre.RawTBSCertificate},
		},
	}}
	sct := ct.SignedCertificateTimestamp{SCTVersion: ct.V1, LogID: ct.LogID{KeyID: logID}, Timestamp: ts}
	input, err := ct.SerializeSCTSignatureInput(sct, entry)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(input)
	sig, err := ecdsa.SignASN1(rand.Reader, f.ctKey, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	sct.Signature = ct.DigitallySigned{Algorithm: cttls.SignatureAndHashAlgorithm{Hash: cttls.SHA256, Signature: cttls.ECDSA}, Signature: sig}
	list, err := ctx509util.MarshalSCTsIntoSCTList([]*ct.SignedCertificateTimestamp{&sct})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := cttls.Marshal(*list)
	if err != nil {
		t.Fatal(err)
	}
	value, err := asn1.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	return pkix.Extension{Id: asn1.ObjectIdentifier(ctx509.OIDExtensionCTSCT), Value: value}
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
// Sigstore bundle JSON (v0.3: certificate, DSSE envelope and the evidence the
// fixture's policy requires: an RFC 3161 timestamp from the fixture TSA in the
// timestamp-authority shape, a Rekor inclusion promise and an SCT-bearing leaf
// in the Public Good shape).
func (f *attestationFixture) bundle(t *testing.T, artifact []byte, id attestationIdentity) []byte {
	t.Helper()
	return f.bundleWith(t, attestationFixtureStatement(t, artifact), id, bundleOptions{})
}

func (f *attestationFixture) bundleWithStatement(t *testing.T, statement []byte, id attestationIdentity) []byte {
	t.Helper()
	return f.bundleWith(t, statement, id, bundleOptions{})
}

// bundleOptions remove or redirect evidence for negative controls.
type bundleOptions struct {
	withoutTlog bool                // no transparency log entry (Public Good shape)
	withoutSCT  bool                // leaf without an SCT (Public Good shape)
	foreignLog  *ca.VirtualSigstore // the inclusion promise comes from a log the root does not pin
}

func (f *attestationFixture) bundleWith(t *testing.T, statement []byte, id attestationIdentity, o bundleOptions) []byte {
	t.Helper()
	leaf, key := f.leafWith(t, id, f.ctKey != nil && !o.withoutSCT)
	const payloadType = "application/vnd.in-toto+json"
	pae := dsse.PAE(payloadType, statement)
	digest := sha256.Sum256(pae)
	sig, err := ecdsa.SignASN1(rand.Reader, key, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	material := &protobundle.VerificationMaterial{
		Content: &protobundle.VerificationMaterial_Certificate{Certificate: &protocommon.X509Certificate{RawBytes: leaf.Raw}},
	}
	switch {
	case f.rekor == nil:
		material.TimestampVerificationData = &protobundle.TimestampVerificationData{
			Rfc3161Timestamps: []*protocommon.RFC3161SignedTimestamp{{SignedTimestamp: f.timestamp(t, sig)}},
		}
	case !o.withoutTlog:
		log := f.rekor
		if o.foreignLog != nil {
			log = o.foreignLog
		}
		envelope := &dsse.Envelope{PayloadType: payloadType, Payload: base64.StdEncoding.EncodeToString(statement), Signatures: []dsse.Signature{{Sig: base64.StdEncoding.EncodeToString(sig)}}}
		entry, err := log.GenerateTlogEntry(leaf, envelope, sig, f.now.Unix(), true)
		if err != nil {
			t.Fatal(err)
		}
		// The library helper keeps the kind and the signed entry timestamp off
		// the protobuf entry; a serialized bundle needs both, so they are
		// completed here with the same log key.
		tle := entry.TransparencyLogEntry()
		tle.KindVersion = &protorekor.KindVersion{Kind: "dsse", Version: "0.0.1"}
		set, err := log.RekorSignPayload(tlog.RekorPayload{
			Body: base64.StdEncoding.EncodeToString(tle.CanonicalizedBody), IntegratedTime: tle.IntegratedTime, LogIndex: tle.LogIndex, LogID: hex.EncodeToString(tle.LogId.KeyId),
		})
		if err != nil {
			t.Fatal(err)
		}
		tle.InclusionPromise = &protorekor.InclusionPromise{SignedEntryTimestamp: set}
		material.TlogEntries = []*protorekor.TransparencyLogEntry{tle}
	}
	pb := &protobundle.Bundle{
		MediaType:            "application/vnd.dev.sigstore.bundle.v0.3+json",
		VerificationMaterial: material,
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

// messageSignatureBundle signs the artifact digest directly (a Sigstore
// "message signature", the shape `cosign sign-blob` produces) under the same
// identity and TSA, with no in-toto statement. It is the F01 negative control:
// a valid artifact signature from the declared publisher is not an attestation.
func (f *attestationFixture) messageSignatureBundle(t *testing.T, artifact []byte, id attestationIdentity) []byte {
	t.Helper()
	leaf, key := f.leaf(t, id)
	digest := sha256.Sum256(artifact)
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
		Content: &protobundle.Bundle_MessageSignature{MessageSignature: &protocommon.MessageSignature{
			MessageDigest: &protocommon.HashOutput{Algorithm: protocommon.HashAlgorithm_SHA2_256, Digest: digest[:]},
			Signature:     sig,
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
