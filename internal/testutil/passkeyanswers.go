package testutil

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"testing"

	"github.com/go-webauthn/webauthn/protocol/webauthncbor"
)

// PasskeyAnswerMarker is the text that [WithBrokenCertificate] and [WithBrokenClientData] plant in the answer of a
// device. The errors of the WebAuthn library quote it, so it shows whether such an error reached a log or an answer.
const PasskeyAnswerMarker = "Zq7x"

// WithBrokenCertificate returns answer, the answer of a device to the addition of a passkey, as one attested by a
// certificate that cannot be read, because of a name in it that holds [PasskeyAnswerMarker].
func WithBrokenCertificate(tb testing.TB, answer json.RawMessage) json.RawMessage {
	tb.Helper()

	return withResponse(tb, answer, "attestationObject", func(encoded []byte) []byte {
		var object struct {
			Format    string         `cbor:"fmt"`
			Statement map[string]any `cbor:"attStmt"`
			AuthData  []byte         `cbor:"authData"`
		}
		if err := webauthncbor.Unmarshal(encoded, &object); err != nil {
			tb.Fatalf("decoding the attestation object: %v", err)
		}

		object.Format = "packed"
		object.Statement = map[string]any{
			"alg": int64(-7), "sig": []byte("signature"), "x5c": []any{brokenCertificate(tb)},
		}

		changed, err := webauthncbor.Marshal(object)
		if err != nil {
			tb.Fatalf("encoding the attestation object: %v", err)
		}

		return changed
	})
}

// WithBrokenClientData returns answer, the answer of a device, with client data that is no JSON where
// [PasskeyAnswerMarker] stands.
func WithBrokenClientData(tb testing.TB, answer json.RawMessage) json.RawMessage {
	tb.Helper()

	return withResponse(tb, answer, "clientDataJSON", func([]byte) []byte {
		return []byte(`{"type":"\u` + PasskeyAnswerMarker + `"}`)
	})
}

// withResponse returns answer with the member name of its response changed by change.
func withResponse(tb testing.TB, answer json.RawMessage, name string, change func([]byte) []byte) json.RawMessage {
	tb.Helper()

	var decoded map[string]any
	if err := json.Unmarshal(answer, &decoded); err != nil {
		tb.Fatalf("decoding the answer: %v", err)
	}

	response, ok := decoded["response"].(map[string]any)
	if !ok {
		tb.Fatalf("the answer %s has no response", answer)
	}

	text, ok := response[name].(string)
	if !ok {
		tb.Fatalf("the answer %s has no %s", answer, name)
	}

	value, err := base64.RawURLEncoding.DecodeString(text)
	if err != nil {
		tb.Fatalf("decoding %s: %v", name, err)
	}

	response[name] = base64.RawURLEncoding.EncodeToString(change(value))

	changed, err := json.Marshal(decoded)
	if err != nil {
		tb.Fatalf("encoding the answer: %v", err)
	}

	return changed
}

// brokenCertificate returns a certificate with a URI among its names that no parser accepts.
func brokenCertificate(tb testing.TB) []byte {
	tb.Helper()

	const generalNameURI = 6

	names, err := asn1.Marshal([]asn1.RawValue{{
		Class: asn1.ClassContextSpecific, Tag: generalNameURI,
		Bytes: []byte("http://" + PasskeyAnswerMarker + " user@example.com:%zz/"),
	}})
	if err != nil {
		tb.Fatalf("encoding the names: %v", err)
	}

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		tb.Fatalf("making a key: %v", err)
	}

	template := &x509.Certificate{
		SerialNumber:    big.NewInt(1),
		ExtraExtensions: []pkix.Extension{{Id: asn1.ObjectIdentifier{2, 5, 29, 17}, Value: names}},
	}

	certificate, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		tb.Fatalf("making a certificate: %v", err)
	}

	return certificate
}
