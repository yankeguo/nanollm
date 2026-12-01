package main

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func testEncoded(params string) string {
	return "$scrypt$" + params + "$" +
		base64.RawStdEncoding.EncodeToString(make([]byte, saltLength)) + "$" +
		base64.RawStdEncoding.EncodeToString(make([]byte, keyLength))
}

func TestGenerateVerifyRoundTripAndRunModes(t *testing.T) {
	var output bytes.Buffer
	require.NoError(t, run(strings.NewReader("correct horse\r\n"), &output, "", false))
	encoded := strings.TrimSuffix(output.String(), "\n")
	require.True(t, strings.HasPrefix(encoded, "$scrypt$ln=15,r=8,p=1$"))
	require.NotContains(t, output.String(), "correct horse")
	require.True(t, verifyScryptPassword(encoded, "correct horse"))
	require.False(t, verifyScryptPassword(encoded, "wrong"))
	require.False(t, verifyScryptPassword(encoded, ""))

	output.Reset()
	require.NoError(t, run(strings.NewReader("correct horse\n"), &output, encoded, true))
	require.Empty(t, output.String(), "verify mode writes no stdout")
	require.ErrorIs(t, run(strings.NewReader("wrong"), &output, encoded, true), errPasswordMismatch)
}

func TestReadPasswordValidation(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input string
		want  string
	}{
		{name: "LF", input: "secret\n", want: "secret"},
		{name: "CRLF", input: "secret\r\n", want: "secret"},
		{name: "surrounding newlines", input: "\r\nsecret\r\n", want: "secret"},
		{name: "spaces are password bytes", input: " secret \n", want: " secret "},
		{name: "maximum length", input: strings.Repeat("x", passwordMaxBytes) + "\r\n", want: strings.Repeat("x", passwordMaxBytes)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := readPassword(strings.NewReader(tc.input))
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}
	for _, input := range []string{"", "\r\n", strings.Repeat("x", passwordMaxBytes+1), strings.Repeat("x", passwordMaxBytes+3)} {
		_, err := readPassword(strings.NewReader(input))
		require.Error(t, err)
	}
	require.Error(t, run(strings.NewReader("secret"), &bytes.Buffer{}, "", true))
}

func TestParseScryptHashRejectsMalformedInput(t *testing.T) {
	valid := testEncoded("ln=15,r=8,p=1")
	parts := strings.Split(valid, "$")
	badSalt := strings.Join([]string{parts[0], parts[1], parts[2], "%%%", parts[4]}, "$")
	badKey := strings.Join([]string{parts[0], parts[1], parts[2], parts[3], "%%%"}, "$")
	shortSalt := strings.Join([]string{parts[0], parts[1], parts[2], "AA", parts[4]}, "$")
	shortKey := strings.Join([]string{parts[0], parts[1], parts[2], parts[3], "AA"}, "$")
	paddedSalt := strings.Join([]string{parts[0], parts[1], parts[2], parts[3] + "=", parts[4]}, "$")

	for _, tc := range []struct {
		name    string
		encoded string
	}{
		{name: "empty", encoded: ""},
		{name: "missing prefix", encoded: "scrypt$ln=15,r=8,p=1$AA$AA"},
		{name: "unknown prefix", encoded: strings.Replace(valid, "$scrypt$", "$argon2$", 1)},
		{name: "missing segment", encoded: "$scrypt$ln=15,r=8,p=1$AA"},
		{name: "extra segment", encoded: valid + "$extra"},
		{name: "missing parameter", encoded: testEncoded("ln=15,r=8")},
		{name: "unknown parameter order", encoded: testEncoded("r=8,ln=15,p=1")},
		{name: "non-decimal parameter", encoded: testEncoded("ln=+15,r=8,p=1")},
		{name: "ln too large", encoded: testEncoded("ln=25,r=8,p=1")},
		{name: "r too large", encoded: testEncoded("ln=15,r=99,p=1")},
		{name: "p too large", encoded: testEncoded("ln=15,r=8,p=99")},
		{name: "ln zero", encoded: testEncoded("ln=0,r=8,p=1")},
		{name: "r zero", encoded: testEncoded("ln=15,r=0,p=1")},
		{name: "p zero", encoded: testEncoded("ln=15,r=8,p=0")},
		{name: "invalid salt base64", encoded: badSalt},
		{name: "invalid hash base64", encoded: badKey},
		{name: "short salt", encoded: shortSalt},
		{name: "short hash", encoded: shortKey},
		{name: "padded salt", encoded: paddedSalt},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parseScryptHash(tc.encoded)
			require.Error(t, err)
			require.False(t, verifyScryptPassword(tc.encoded, "secret"))
		})
	}
}

func TestParseScryptHashParameterBounds(t *testing.T) {
	for _, params := range []string{"ln=1,r=1,p=1", "ln=20,r=32,p=16"} {
		h, err := parseScryptHash(testEncoded(params))
		require.NoError(t, err)
		require.NotNil(t, h)
	}
}

func TestGenerateScryptHashRejectsInvalidInputs(t *testing.T) {
	salt := make([]byte, saltLength)
	_, err := generateScryptHash("", salt)
	require.ErrorContains(t, err, "empty")
	_, err = generateScryptHash(strings.Repeat("x", passwordMaxBytes+1), salt)
	require.ErrorContains(t, err, "at most")
	_, err = generateScryptHash("secret", make([]byte, saltLength-1))
	require.ErrorContains(t, err, "salt")
}
