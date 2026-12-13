package rfid

import (
	"bytes"
	"testing"
)

func TestPN532CommandFrameGetFirmwareVersion(t *testing.T) {
	got := pn532CommandFrame(0x02, nil)
	want := []byte{0x00, 0x00, 0xFF, 0x02, 0xFE, 0xD4, 0x02, 0x2A, 0x00}
	if !bytes.Equal(got, want) {
		t.Fatalf("unexpected frame: got % X want % X", got, want)
	}
}

func TestPN532CommandFrameSAMConfigurationChecksum(t *testing.T) {
	got := pn532CommandFrame(0x14, []byte{0x01, 0x14, 0x01})
	if len(got) != 12 {
		t.Fatalf("unexpected frame length %d: % X", len(got), got)
	}
	if byte(got[3]+got[4]) != 0 {
		t.Fatalf("invalid length checksum: % X", got)
	}
	sum := byte(0)
	for _, b := range got[5 : len(got)-1] {
		sum += b
	}
	if sum != 0 {
		t.Fatalf("invalid data checksum: sum=%02X frame=% X", sum, got)
	}
}

func TestParsePN532ISO14443AUID(t *testing.T) {
	payload := []byte{
		0x01,       // one target
		0x01,       // target number
		0x04, 0x00, // SENS_RES
		0x08, // SEL_RES
		0x07, // NFCID length
		0x04, 0xA1, 0xB2, 0xC3, 0xD4, 0xE5, 0xF6,
	}
	uid, found, err := parsePN532ISO14443AUID(payload)
	if err != nil {
		t.Fatal(err)
	}
	if !found || uid != "04A1B2C3D4E5F6" {
		t.Fatalf("unexpected uid=%q found=%v", uid, found)
	}
}

func TestParsePN532ISO14443ANoTarget(t *testing.T) {
	uid, found, err := parsePN532ISO14443AUID([]byte{0x00})
	if err != nil || found || uid != "" {
		t.Fatalf("expected no target, uid=%q found=%v err=%v", uid, found, err)
	}
}

func TestParsePN532ISO14443ARejectsTruncatedUID(t *testing.T) {
	_, _, err := parsePN532ISO14443AUID([]byte{1, 1, 4, 0, 8, 7, 0xAA})
	if err == nil {
		t.Fatal("expected truncated UID to fail")
	}
}
