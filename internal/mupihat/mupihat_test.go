package mupihat

import "testing"

func TestUint16FromBytesAndTwosComplement(t *testing.T) {
	if got := uint16FromBytes(0x1E, 0x78); got != 7800 {
		t.Fatalf("uint16FromBytes: got %d, want 7800", got)
	}
	if got := int16TwosComplement(uint16FromBytes(0x01, 0xF4)); got != 500 {
		t.Fatalf("positive twos complement: got %d, want 500", got)
	}
	// -500 in 16-bit two's complement: 65536-500 = 65036 = 0xFE0C.
	if got := int16TwosComplement(uint16FromBytes(0xFE, 0x0C)); got != -500 {
		t.Fatalf("negative twos complement: got %d, want -500", got)
	}
}

func TestDecodeBatteryVoltageAndCurrent(t *testing.T) {
	raw := RawRegisters{
		VBATHi: 0x1E, VBATLo: 0x78, // 7800 mV
		IBATHi: 0x01, IBATLo: 0xF4, // +500 mA (charging)
	}
	tel := Decode(raw)
	if tel.BatteryVoltageMV != 7800 {
		t.Fatalf("BatteryVoltageMV = %d, want 7800", tel.BatteryVoltageMV)
	}
	if tel.BatteryCurrentMA != 500 {
		t.Fatalf("BatteryCurrentMA = %d, want 500", tel.BatteryCurrentMA)
	}
}

func TestDecodeDischargingCurrentIsNegative(t *testing.T) {
	raw := RawRegisters{IBATHi: 0xFE, IBATLo: 0x0C} // -500 mA
	tel := Decode(raw)
	if tel.BatteryCurrentMA != -500 {
		t.Fatalf("BatteryCurrentMA = %d, want -500 (discharging)", tel.BatteryCurrentMA)
	}
}

func TestDecodeTemperaturePositiveAndNegative(t *testing.T) {
	// +25.0 degC -> TDIE_ADC = 50 (0.5 degC/bit) -> 0x0032
	tel := Decode(RawRegisters{TDIEHi: 0x00, TDIELo: 0x32})
	if tel.TemperatureC != 25.0 {
		t.Fatalf("TemperatureC = %v, want 25.0", tel.TemperatureC)
	}
	// -10.0 degC -> TDIE_ADC = -20 -> two's complement 0xFFEC
	tel = Decode(RawRegisters{TDIEHi: 0xFF, TDIELo: 0xEC})
	if tel.TemperatureC != -10.0 {
		t.Fatalf("TemperatureC = %v, want -10.0", tel.TemperatureC)
	}
}

func TestDecodeChargeState(t *testing.T) {
	cases := map[byte]ChargeState{
		0x00: ChargeNotCharging,
		0x20: ChargeTrickle,
		0x40: ChargePreCharge,
		0x60: ChargeFastCharge,
		0x80: ChargeTaper,
		0xC0: ChargeTopOff,
		0xE0: ChargeDone,
	}
	for reg1C, want := range cases {
		if got := DecodeChargeState(reg1C); got != want {
			t.Errorf("DecodeChargeState(0x%02X) = %v, want %v", reg1C, got, want)
		}
	}
	if ChargeFastCharge.String() != "fast_charge" {
		t.Fatalf("unexpected String(): %q", ChargeFastCharge.String())
	}
}

func TestDecodeStatusBits(t *testing.T) {
	// PG_STAT(bit3) + AC1(bit1) + VBUS(bit0) set, WD_STAT(bit5)/AC2(bit2) clear.
	raw := RawRegisters{ChargerStatus0: 0x0B, ChargerStatus2: 0x01}
	tel := Decode(raw)
	if !tel.ExternalPowerPresent || !tel.ACPresent || !tel.VBUSPresent {
		t.Fatalf("expected power/AC/VBUS present, got %+v", tel)
	}
	if tel.WatchdogExpired {
		t.Fatal("expected WatchdogExpired false")
	}
	if !tel.BatteryPresent {
		t.Fatal("expected BatteryPresent true")
	}

	raw2 := RawRegisters{ChargerStatus0: 0x20, ChargerStatus2: 0x00}
	tel2 := Decode(raw2)
	if tel2.ExternalPowerPresent || tel2.ACPresent || tel2.VBUSPresent || tel2.BatteryPresent {
		t.Fatalf("expected everything false except watchdog, got %+v", tel2)
	}
	if !tel2.WatchdogExpired {
		t.Fatal("expected WatchdogExpired true")
	}
}

func TestDecodeWatchdogTimeoutStage(t *testing.T) {
	if got := DecodeWatchdogTimeout(0x05); got != Watchdog40s {
		t.Fatalf("got %v, want Watchdog40s", got)
	}
	if Watchdog40s.String() != "40s" {
		t.Fatalf("unexpected String(): %q", Watchdog40s.String())
	}
	if got := DecodeWatchdogTimeout(0x00); got != WatchdogDisabled {
		t.Fatalf("got %v, want WatchdogDisabled", got)
	}
}

func TestDecodeChargerConfigurationDiagnostics(t *testing.T) {
	raw := RawRegisters{
		MinimalSystemVoltage: 0x12,
		ChargeVoltageHi:      0x03, ChargeVoltageLo: 0x48,
		ChargeCurrentHi: 0x00, ChargeCurrentLo: 0xC8,
		InputCurrentHi: 0x00, InputCurrentLo: 0xE0,
		RechargeControl: 0x63,
		ADCControl:      0xB0,
	}
	tel := Decode(raw)
	if tel.MinimalSystemVoltageMV != 7000 || tel.ChargeVoltageLimitMV != 8400 ||
		tel.ChargeCurrentLimitMA != 2000 || tel.InputCurrentLimitMA != 2240 {
		t.Fatalf("unexpected charger diagnostics: %+v", tel)
	}
	if tel.CellCount != 2 || !tel.ADCEnabled {
		t.Fatalf("unexpected CELL/ADC diagnostics: %+v", tel)
	}
	if got := EncodeCellCount(0xE3, 2); got != 0x63 {
		t.Fatalf("EncodeCellCount preserved wrong bits: 0x%02X", got)
	}
}

func TestNeedsADCEnableAndWritePreservesOtherBits(t *testing.T) {
	if !NeedsADCEnable(0x00) {
		t.Fatal("expected ADC_EN clear on 0x00 to need enabling")
	}
	if NeedsADCEnable(0x80) {
		t.Fatal("expected ADC_EN already set on 0x80 to not need enabling")
	}
	// Other bits (ADC_SAMPLE etc.) set, ADC_EN clear: the write must only
	// add bit 7, leaving 0x3F's other bits untouched.
	if got := ADCEnableWrite(0x3F); got != 0xBF {
		t.Fatalf("ADCEnableWrite(0x3F) = 0x%02X, want 0xBF (only ADC_EN added)", got)
	}
}

func TestBatteryPercentInterpolatesAndClamps(t *testing.T) {
	// Ansmann 2S1P-style profile from docs/mupihat.md.
	v0, v25, v50, v75, v100 := 6700, 7000, 7400, 7800, 8100
	cases := []struct {
		mv   int
		want int
	}{
		{6700, 0}, {8100, 100},
		{6000, 0},   // below v0 clamps to 0
		{9000, 100}, // above v100 clamps to 100
		{7000, 25}, {7400, 50}, {7800, 75},
		{7200, 37}, // interpolated between v25(7000)=25% and v50(7400)=50%: (200/400)*25+25=37.5 -> rounds to 37 or 38
	}
	for _, c := range cases {
		got, ok := BatteryPercent(c.mv, v0, v25, v50, v75, v100)
		if !ok {
			t.Fatalf("BatteryPercent(%d): unexpected ok=false", c.mv)
		}
		if c.mv == 7200 {
			if got < 37 || got > 38 {
				t.Errorf("BatteryPercent(7200) = %d, want ~37-38", got)
			}
			continue
		}
		if got != c.want {
			t.Errorf("BatteryPercent(%d) = %d, want %d", c.mv, got, c.want)
		}
	}
}

func TestBatteryPercentFlatProfileClampsRatherThanDividesByZero(t *testing.T) {
	// All thresholds identical: every voltage is either <= v0 (clamps to 0)
	// or >= v100 (clamps to 100) before the interpolation loop -- the caller
	// (store.ValidateBoxSettings) already rejects a non-monotonic profile,
	// so BatteryPercent itself never actually reaches a zero-span segment.
	if got, ok := BatteryPercent(7000, 7000, 7000, 7000, 7000, 7000); !ok || got != 0 {
		t.Fatalf("BatteryPercent on a flat profile = (%d,%v), want (0,true)", got, ok)
	}
}

func TestInputCurrentLimitProfilesMapExactlyToRegisterValues(t *testing.T) {
	// 10 mA per bit, IINDPM[8:0] in REG06 (bit 8) and REG07 (bits 7:0).
	cases := []struct {
		mA       int
		hi, lo   byte
		register uint16
	}{
		{1790, 0x00, 0xB3, 179},
		{2200, 0x00, 0xDC, 220},
		{2700, 0x01, 0x0E, 270},
		{100, 0x00, 0x0A, 10},   // chip minimum
		{3000, 0x01, 0x2C, 300}, // POR default 0x12C
		{3300, 0x01, 0x4A, 330}, // chip maximum
	}
	for _, tc := range cases {
		hi, lo, err := EncodeInputCurrentLimit(tc.mA)
		if err != nil {
			t.Fatalf("%d mA: %v", tc.mA, err)
		}
		if hi != tc.hi || lo != tc.lo {
			t.Fatalf("%d mA encodes to %02X %02X, want %02X %02X", tc.mA, hi, lo, tc.hi, tc.lo)
		}
		if uint16(hi)<<8|uint16(lo) != tc.register {
			t.Fatalf("%d mA register value %d, want %d", tc.mA, uint16(hi)<<8|uint16(lo), tc.register)
		}
		if got := DecodeInputCurrentLimit(hi, lo); got != tc.mA {
			t.Fatalf("read-back of %d mA decodes to %d mA", tc.mA, got)
		}
	}
}

func TestInputCurrentLimitRejectsValuesTheChipCannotRepresent(t *testing.T) {
	for _, mA := range []int{-10, 0, 90, 105, 1795, 3310, 4000} {
		if _, _, err := EncodeInputCurrentLimit(mA); err == nil {
			t.Fatalf("%d mA must be rejected", mA)
		}
	}
}

func TestDecodeInputCurrentLimitIgnoresReservedBits(t *testing.T) {
	// 2240 mA as read from the real MuPiHAT (REG06=0x00, REG07=0xE0).
	if got := DecodeInputCurrentLimit(0x00, 0xE0); got != 2240 {
		t.Fatalf("2240 mA register decodes to %d", got)
	}
	// Reserved bits 15:9 must never inflate the value.
	if got := DecodeInputCurrentLimit(0xFE, 0xE0); got != 2240 {
		t.Fatalf("reserved bits leaked into the limit: %d", got)
	}
}

func TestInputCurrentProfilesAreExactlySafeMediumHigh(t *testing.T) {
	want := []int{1790, 2200, 2700}
	if len(InputCurrentProfilesMA) != len(want) {
		t.Fatalf("profiles = %v", InputCurrentProfilesMA)
	}
	for i, mA := range want {
		if InputCurrentProfilesMA[i] != mA || !ValidInputCurrentProfile(mA) {
			t.Fatalf("profile %d: %v", i, InputCurrentProfilesMA)
		}
	}
	for _, mA := range []int{0, 1000, 2100, 2240, 3000, 3300} {
		if ValidInputCurrentProfile(mA) {
			t.Fatalf("%d mA must not be a profile", mA)
		}
	}
}

func TestDecodeReportsInputCurrentRegulation(t *testing.T) {
	tel := Decode(RawRegisters{InputCurrentHi: 0x00, InputCurrentLo: 0xDC, ChargerStatus0: 0x8F})
	if tel.InputCurrentLimitMA != 2200 || !tel.InputCurrentRegulating {
		t.Fatalf("limit/regulating = %d/%v", tel.InputCurrentLimitMA, tel.InputCurrentRegulating)
	}
	tel = Decode(RawRegisters{InputCurrentHi: 0x00, InputCurrentLo: 0xDC, ChargerStatus0: 0x0F})
	if tel.InputCurrentRegulating {
		t.Fatal("IINDPM_STAT clear must not report regulation")
	}
}

func TestDecodeMasksReservedChargeLimitBits(t *testing.T) {
	got := Decode(RawRegisters{ChargeCurrentHi: 0x20, ChargeCurrentLo: 0xC8, ChargeVoltageHi: 0xF3, ChargeVoltageLo: 0x48})
	if got.ChargeCurrentLimitMA != 2000 || got.ChargeVoltageLimitMV != 8400 {
		t.Fatalf("ICHG %d mA, VREG %d mV; want 2000 / 8400", got.ChargeCurrentLimitMA, got.ChargeVoltageLimitMV)
	}
}
