package enrollment

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Only the enrollment wire is simulated. Connect, credential persistence,
// profile migration, source CAS and subsequent public SDK reads are real.
type Fixture struct {
	server   *httptest.Server
	ca       *x509.Certificate
	key      *ecdsa.PrivateKey
	requests atomic.Int32
}

type upgradeDescriptor struct {
	SchemaVersion         int      `json:"schema_version"`
	GatewayID             string   `json:"gateway_id"`
	PublicURL             string   `json:"public_url"`
	Issuer                string   `json:"issuer"`
	NativeClientID        string   `json:"native_client_id"`
	Audience              string   `json:"audience"`
	EnrollmentURL         string   `json:"enrollment_url"`
	SelfEnrollmentURL     string   `json:"self_enrollment_url"`
	RevokeURL             string   `json:"revoke_url"`
	DeviceWSSURL          string   `json:"device_wss_url"`
	DeviceCAPEM           string   `json:"device_ca_pem"`
	SupportedWireVersions []int    `json:"supported_wire_versions"`
	Capabilities          []string `json:"capabilities"`
}

func New(t *testing.T) *Fixture {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "upgrade fixture CA"}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(90 * 24 * time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	ca, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	fixture := &Fixture{ca: ca, key: key}
	fixture.server = httptest.NewTLSServer(http.HandlerFunc(fixture.serve))
	t.Cleanup(fixture.server.Close)
	return fixture
}

func (f *Fixture) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	base := f.server.URL
	switch r.URL.Path {
	case "/.well-known/delegation-gateway":
		descriptor := upgradeDescriptor{SchemaVersion: 1, GatewayID: "upgrade-gateway", PublicURL: base, Issuer: base + "/", NativeClientID: "native-client", Audience: base + "/mcp", EnrollmentURL: base + "/v1/enroll", SelfEnrollmentURL: base + "/v1/self/enroll", RevokeURL: base + "/v1/self/devices/revoke", DeviceWSSURL: "wss://" + strings.TrimPrefix(base, "https://") + "/device", DeviceCAPEM: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: f.ca.Raw})), SupportedWireVersions: []int{1, 2}, Capabilities: []string{"self-enrollment-v1"}}
		if err := json.NewEncoder(w).Encode(descriptor); err != nil {
			http.Error(w, "fixture encoding failed", 500)
		}
	case "/.well-known/oauth-protected-resource/mcp":
		value := struct {
			Resource string   `json:"resource"`
			Servers  []string `json:"authorization_servers"`
		}{base + "/mcp", []string{base + "/"}}
		if err := json.NewEncoder(w).Encode(value); err != nil {
			http.Error(w, "fixture encoding failed", 500)
		}
	case "/v1/enroll":
		f.enroll(w, r)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (f *Fixture) enroll(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Token        string `json:"token"`
		CSR          string `json:"csr_der_base64"`
		RequireOwned bool   `json:"require_owned"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10)).Decode(&request); err != nil || !request.RequireOwned {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	der, err := base64.StdEncoding.DecodeString(request.CSR)
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	csr, err := x509.ParseCertificateRequest(der)
	if err != nil || csr.CheckSignature() != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	now := time.Now().UTC().Truncate(time.Second).Add(-time.Minute)
	template := &x509.Certificate{SerialNumber: big.NewInt(2), NotBefore: now, NotAfter: now.Add(30 * 24 * time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, BasicConstraintsValid: true, URIs: []*url.URL{{Scheme: "spiffe", Host: "delegation-layer", Path: "/device/upgrade-device"}, {Scheme: "urn", Opaque: "delegation-layer:credential:upgrade-epoch:1"}}}
	certificate, err := x509.CreateCertificate(rand.Reader, template, f.ca, csr.PublicKey, f.key)
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	f.requests.Add(1)
	response := struct {
		Device      string `json:"device_id"`
		Epoch       string `json:"epoch"`
		Generation  uint64 `json:"generation"`
		Mode        string `json:"mode"`
		Certificate string `json:"certificate_der_base64"`
	}{"upgrade-device", "upgrade-epoch", 1, "regular", base64.StdEncoding.EncodeToString(certificate)}
	if err = json.NewEncoder(w).Encode(response); err != nil {
		http.Error(w, "fixture encoding failed", 500)
	}
}

func (f *Fixture) Certificate() *x509.Certificate {
	return f.server.Certificate()
}

func (f *Fixture) URL() string     { return f.server.URL }
func (f *Fixture) Requests() int32 { return f.requests.Load() }
