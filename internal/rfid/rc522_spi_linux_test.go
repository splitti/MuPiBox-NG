package rfid

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestRC522CRCAKnownVectors(t *testing.T) {
	// ISO14443A, Select CL1 with UID DE AD BE EF / BCC 22.
	if got := rc522CRCA([]byte{0x93, 0x70, 0xde, 0xad, 0xbe, 0xef, 0x22}); got != [2]byte{0xb9, 0x9c} {
		t.Fatalf("CRC-A select: got %x", got)
	}
	if got := rc522CRCA([]byte{0x08}); got != [2]byte{0xb6, 0xdd} {
		t.Fatalf("CRC-A SAK: got %x", got)
	}
}

func TestRC522ReadUID4Byte(t *testing.T) {
	calls := 0
	exchange := func(tx []byte, bits byte) ([]byte, error) {
		calls++
		switch calls {
		case 1:
			if !reflect.DeepEqual(tx, []byte{0x26}) || bits != 7 {
				t.Fatalf("REQA %x %d", tx, bits)
			}
			return []byte{0x04, 0x00}, nil
		case 2:
			if !reflect.DeepEqual(tx, []byte{0x93, 0x20}) || bits != 0 {
				t.Fatalf("anticoll %x", tx)
			}
			return []byte{0xde, 0xad, 0xbe, 0xef, 0x22}, nil
		case 3:
			want := []byte{0x93, 0x70, 0xde, 0xad, 0xbe, 0xef, 0x22, 0xb9, 0x9c}
			if !reflect.DeepEqual(tx, want) || bits != 0 {
				t.Fatalf("select %x", tx)
			}
			return []byte{0x08, 0xb6, 0xdd}, nil
		default:
			t.Fatalf("unexpected extra exchange %d", calls)
		}
		return nil, nil
	}
	got, err := rc522ReadUID(exchange)
	if err != nil || got != "DEADBEEF" || calls != 3 {
		t.Fatalf("UID=%q calls=%d err=%v", got, calls, err)
	}
}

func TestRC522ReadUID7Byte(t *testing.T) {
	// CL1 cascade tag (88), CL2 contains the final four UID bytes.
	calls := 0
	exchange := func(tx []byte, bits byte) ([]byte, error) {
		calls++
		switch calls {
		case 1:
			return []byte{0x44, 0x00}, nil
		case 2:
			return []byte{0x88, 0x04, 0xa1, 0xb2, 0x9f}, nil
		case 3:
			if tx[0] != 0x93 || tx[1] != 0x70 {
				t.Fatalf("CL1 select %x", tx)
			}
			sak := []byte{0x04}
			crc := rc522CRCA(sak)
			return append(sak, crc[:]...), nil
		case 4:
			if !reflect.DeepEqual(tx, []byte{0x95, 0x20}) {
				t.Fatalf("CL2 anticoll %x", tx)
			}
			return []byte{0xc3, 0xd4, 0xe5, 0xf6, 0x04}, nil
		case 5:
			if tx[0] != 0x95 || tx[1] != 0x70 {
				t.Fatalf("CL2 select %x", tx)
			}
			sak := []byte{0x08}
			crc := rc522CRCA(sak)
			return append(sak, crc[:]...), nil
		default:
			t.Fatalf("unexpected exchange %d", calls)
		}
		return nil, nil
	}
	got, err := rc522ReadUID(exchange)
	if err != nil || got != "04A1B2C3D4E5F6" {
		t.Fatalf("uid %q: %v", got, err)
	}
}

func TestRC522ReadUID10Byte(t *testing.T) {
	// Two cascade tags followed by the final CL3 UID part.
	calls := 0
	exchange := func(tx []byte, bits byte) ([]byte, error) {
		calls++
		switch calls {
		case 1:
			return []byte{0x44, 0x03}, nil
		case 2:
			return []byte{0x88, 0x04, 0x11, 0x22, 0xbf}, nil
		case 3, 5, 7:
			var sak byte = 0x04
			if calls == 7 {
				sak = 0x08
			}
			crc := rc522CRCA([]byte{sak})
			return []byte{sak, crc[0], crc[1]}, nil
		case 4:
			if !reflect.DeepEqual(tx, []byte{0x95, 0x20}) {
				t.Fatalf("unexpected CL2 %x", tx)
			}
			return []byte{0x88, 0x33, 0x44, 0x55, 0xaa}, nil
		case 6:
			if !reflect.DeepEqual(tx, []byte{0x97, 0x20}) {
				t.Fatalf("unexpected CL3 %x", tx)
			}
			return []byte{0x66, 0x77, 0x88, 0x99, 0x00}, nil
		default:
			t.Fatalf("unexpected call %d: %x", calls, tx)
		}
		return nil, nil
	}
	got, err := rc522ReadUID(exchange)
	if err != nil || got != "04112233445566778899" || calls != 7 {
		t.Fatalf("uid=%q calls=%d err=%v", got, calls, err)
	}
}

func TestRC522RejectsBCCAndSAKErrors(t *testing.T) {
	tests := []struct {
		name     string
		anticoll []byte
		sak      []byte
	}{
		{"wrong BCC", []byte{1, 2, 3, 4, 0}, nil},
		{"wrong SAK CRC", []byte{1, 2, 3, 4, 4}, []byte{8, 0, 0}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := rc522ReadUID(func(tx []byte, bits byte) ([]byte, error) {
				switch len(tx) {
				case 1:
					return []byte{4, 0}, nil
				case 2:
					return tc.anticoll, nil
				default:
					return tc.sak, nil
				}
			})
			if !errors.Is(err, errRC522Collision) {
				t.Fatalf("err %v", err)
			}
		})
	}
}

func TestDetectRC522SPICandidates(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"spidev0.0", "spidev1.0", "ttyUSB0"} {
		if err := os.WriteFile(filepath.Join(root, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	got := DetectRC522SPICandidates(root)
	if len(got) != 1 || got[0].DevicePath != "/dev/spidev0.0" || got[0].ReaderType != ReaderTypeRC522SPI {
		t.Fatalf("unexpected RC522 candidates: %#v", got)
	}
}
