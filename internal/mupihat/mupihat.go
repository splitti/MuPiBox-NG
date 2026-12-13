// Package mupihat decodes MuPiHAT V3.x battery/charger telemetry from the
// BQ25792 charger IC's register map. This package is pure decode logic --
// it never touches I2C hardware itself (see cmd/mupibox-system-agent, the
// only process allowed to do that) so it can be fully unit tested.
//
// Register addresses, bit layouts and scale factors below were extracted
// from the old MuPiBox project's reference driver (splitti/MuPiBox,
// scripts/mupihat/mupihat_bq25792.py) and cross-checked against the BQ25792
// datasheet's own register descriptions embedded as docstrings there --
// never copied wholesale (that ~250KB Python library also configures
// charge parameters, OTG, thermal regulation etc.; NG implements only the
// telemetry plus the narrowly scoped CELL/ADC safety preparation documented
// in docs/mupihat.md). See that file for the full policy and field findings.
package mupihat

import "fmt"

// Register addresses used for MuPiHAT telemetry and the narrowly scoped
// charger-safety preparation. Normal operation is read-mostly; the system
// agent may verify/repair CELL and ADC_EN, and may issue REG_RST once as a
// recovery when a verified write does not stick. Charge-voltage/current
// registers are diagnostics only for now.
const (
	RegMinimalSystemVoltage = 0x00 // VSYSMIN, 250 mV/bit + 2500 mV offset
	RegChargeVoltageLimit   = 0x01 // VREG, 2 bytes, 10 mV/bit
	RegChargeCurrentLimit   = 0x03 // ICHG, 2 bytes, 10 mA/bit
	RegInputCurrentLimit    = 0x06 // IINDPM, 2 bytes, 10 mA/bit
	RegTerminationControl   = 0x09 // REG_RST command bit 6
	RegRechargeControl      = 0x0A // CELL[7:6], TRECHG/VRECHG in lower bits
	RegChargerControl0      = 0x0F // EN_CHG bit 5; cleared only as CELL fail-safe
	RegChargerControl1      = 0x10 // WD_RST (never set), WATCHDOG[2:0] (switched off with a battery profile)
	RegChargerControl5      = 0x14 // EN_IBAT bit 5 (observed only)
	RegChargerStatus0       = 0x1B // PG_STAT, WD_STAT, AC1/AC2/VBUS present
	RegChargerStatus1       = 0x1C // CHG_STAT, VBUS_STAT
	RegChargerStatus2       = 0x1D // VBAT_PRESENT_STAT
	RegADCControl           = 0x2E // ADC_EN (bit7), verified/recovered by system agent
	RegIBUSADC              = 0x31 // 2 bytes, signed, 1 mA/bit
	RegIBATADC              = 0x33 // 2 bytes, signed, 1 mA/bit
	RegVBUSADC              = 0x35 // 2 bytes, unsigned, 1 mV/bit
	RegVBATADC              = 0x3B // 2 bytes, unsigned, 1 mV/bit
	RegTDIEADC              = 0x41 // 2 bytes, signed, 0.5 degC/bit
)

// ADCEnableBit is bit 7 of RegADCControl (ADC_EN). RegisterResetBit is
// REG_RST in REG09. All configuration writes are read back and verified; the
// reset command is followed by a full CELL/ADC re-validation because REG_RST
// intentionally restores POR-derived charger settings.
const (
	ADCEnableBit     = 0x80
	RegisterResetBit = 0x40
	ChargerEnableBit = 0x20
	// IBATSensingBit is EN_IBAT in REG14: the discharge current sensing for
	// IBAT_ADC, off after power-on. While it is off, IBAT_ADC reads about 0
	// on battery, so the load current is unknown.
	IBATSensingBit = 0x20
	// WatchdogMask is WATCHDOG[2:0] in REG10, WatchdogResetBit WD_RST.
	// An expired I2C watchdog puts the charger registers back to their
	// defaults (a MuPiHAT box fell back every 40 s, once to CELL 4S), so
	// with a battery profile the agent switches it off (WATCHDOG=000).
	WatchdogMask     = 0x07
	WatchdogResetBit = 0x08
)

// IINDPM (REG06/07) is a 9-bit field, IINDPM[8:0], in a big-endian register
// pair (REG06 holds bit 8, REG07 bits 7:0; the other REG06 bits are reserved).
// Step 10 mA, range 100..3300 mA, POR 3000 mA. Sources: BQ25792 register map as
// mirrored by the Linux bq257xx driver (BQ25792_REG06_IINDPM_MASK GENMASK(8,0),
// _STEP_UA 10000, _MIN_UA 100000, _MAX_UA 3300000) and the reference driver's
// REG06_Input_Current_Limit. IINDPM_STAT (REG1B bit 7) reports that the input
// current regulation is active, i.e. the limit is what holds the current back.
const (
	InputCurrentStepMA     = 10
	InputCurrentMinMA      = 100
	InputCurrentMaxMA      = 3300
	inputCurrentFieldMask  = 0x01FF
	inputCurrentRegulating = 0x80 // REG1B bit 7, IINDPM_STAT
)

// InputCurrentProfilesMA are the only input-current limits NG ever writes
// (Safe / Medium / High in the Admin UI). All are exact multiples of the
// 10 mA register step, so no rounding is involved.
var InputCurrentProfilesMA = []int{1790, 2200, 2700}

// ValidInputCurrentProfile reports whether mA is one of the supported profiles.
func ValidInputCurrentProfile(mA int) bool {
	for _, profile := range InputCurrentProfilesMA {
		if profile == mA {
			return true
		}
	}
	return false
}

// EncodeInputCurrentLimit returns the REG06 (high) and REG07 (low) bytes for an
// exact multiple of 10 mA in the chip's valid range.
func EncodeInputCurrentLimit(mA int) (hi, lo byte, err error) {
	if mA < InputCurrentMinMA || mA > InputCurrentMaxMA || mA%InputCurrentStepMA != 0 {
		return 0, 0, fmt.Errorf("input current limit %d mA is not a multiple of %d mA in %d..%d mA",
			mA, InputCurrentStepMA, InputCurrentMinMA, InputCurrentMaxMA)
	}
	field := uint16(mA/InputCurrentStepMA) & inputCurrentFieldMask
	return byte(field >> 8), byte(field), nil
}

// DecodeInputCurrentLimit converts the REG06/07 pair into mA, ignoring the
// reserved bits.
func DecodeInputCurrentLimit(hi, lo byte) int {
	return int(uint16FromBytes(hi, lo)&inputCurrentFieldMask) * InputCurrentStepMA
}

// ChargeState mirrors REG1C's CHG_STAT[7:5] field.
type ChargeState int

const (
	ChargeNotCharging ChargeState = iota
	ChargeTrickle
	ChargePreCharge
	ChargeFastCharge
	ChargeTaper
	ChargeReserved
	ChargeTopOff
	ChargeDone
)

func (s ChargeState) String() string {
	switch s {
	case ChargeNotCharging:
		return "not_charging"
	case ChargeTrickle:
		return "trickle"
	case ChargePreCharge:
		return "pre_charge"
	case ChargeFastCharge:
		return "fast_charge"
	case ChargeTaper:
		return "taper"
	case ChargeTopOff:
		return "top_off"
	case ChargeDone:
		return "done"
	default:
		return "reserved"
	}
}

// WatchdogTimeout mirrors REG10's WATCHDOG[2:0] field -- MuPiBox-NG only
// ever reads this (see docs/mupihat.md): it neither feeds nor disables the
// chip's I2C watchdog, so whatever timeout stage the chip is currently
// configured for (by whichever process last set it, or its POR default)
// is reported as-is.
type WatchdogTimeout int

const (
	WatchdogDisabled WatchdogTimeout = iota
	Watchdog0500ms
	Watchdog1s
	Watchdog2s
	Watchdog20s
	Watchdog40s
	Watchdog80s
	Watchdog160s
)

func (w WatchdogTimeout) String() string {
	switch w {
	case WatchdogDisabled:
		return "disabled"
	case Watchdog0500ms:
		return "0.5s"
	case Watchdog1s:
		return "1s"
	case Watchdog2s:
		return "2s"
	case Watchdog20s:
		return "20s"
	case Watchdog40s:
		return "40s"
	case Watchdog80s:
		return "80s"
	case Watchdog160s:
		return "160s"
	default:
		return "unknown"
	}
}

// Telemetry is the normalized, decoded snapshot MuPiBox-NG exposes over its
// own API -- never the raw register dump (see docs/mupihat.md's admin UI
// requirement to not show every register unfiltered).
type Telemetry struct {
	BatteryVoltageMV       int // VBAT_ADC, always >= 0
	BatteryCurrentMA       int // IBAT_ADC: positive = charging, negative = discharging
	InputVoltageMV         int // VBUS_ADC, always >= 0
	InputCurrentMA         int // IBUS_ADC: positive = VBUS->PMID, negative = PMID->VBUS
	TemperatureC           float64
	ChargeState            ChargeState
	BatteryPresent         bool            // VBAT_PRESENT_STAT
	ExternalPowerPresent   bool            // PG_STAT ("power good", i.e. a usable input is present)
	ACPresent              bool            // AC1_PRESENT_STAT || AC2_PRESENT_STAT
	VBUSPresent            bool            // VBUS_PRESENT_STAT
	WatchdogTimeoutStage   WatchdogTimeout // observed only, see WatchdogTimeout doc
	WatchdogExpired        bool            // WD_STAT: the chip's own watchdog already timed out
	CellCount              int             // CELL[7:6], decoded as 1S..4S
	ADCEnabled             bool            // ADC_EN read back from REG2E
	MinimalSystemVoltageMV int             // VSYSMIN
	ChargeVoltageLimitMV   int             // VREG
	ChargeCurrentLimitMA   int             // ICHG
	InputCurrentLimitMA    int             // IINDPM register limit (external ILIM may clamp lower)
	InputCurrentRegulating bool            // IINDPM_STAT: input current regulation is active (limit reached)
	IBATDischargeSensing   bool            // EN_IBAT: IBAT_ADC also measures the discharge current
	// Input-current-limit management (see docs/mupihat.md): the agent writes the
	// configured profile when it differs from the chip and reads it back.
	InputCurrentTargetMA     int    // limit the backend asked for, 0 = not managed
	InputCurrentLimitApplied bool   // true only for the read that had to (re)write IINDPM
	InputCurrentLimitError   string // why the write could not be verified, empty when fine
	RecoveryPerformed        bool   // true only for the read that had to repair/recover the charger
	RecoveryReason           string // short machine-readable reason for diagnostics
}

// int16FromBytes decodes a big-endian 16-bit register pair the way the
// reference driver's own combine step does it: value = (hi<<8)|lo, i.e. the
// most significant byte lives at the lower register address.
func uint16FromBytes(hi, lo byte) uint16 { return uint16(hi)<<8 | uint16(lo) }

// int16TwosComplement matches the reference driver's own twos_complement()
// helper (IBUS/IBAT/TDIE are documented as 2's complement 16-bit values).
func int16TwosComplement(raw uint16) int {
	if raw&0x8000 != 0 {
		return -(0x10000 - int(raw))
	}
	return int(raw)
}

// DecodeChargeState extracts CHG_STAT from a raw REG1C byte.
func DecodeChargeState(reg1C byte) ChargeState { return ChargeState((reg1C >> 5) & 0x07) }

// DecodeWatchdogTimeout extracts WATCHDOG[2:0] from a raw REG10 byte.
func DecodeWatchdogTimeout(reg10 byte) WatchdogTimeout { return WatchdogTimeout(reg10 & 0x07) }

// NeedsADCEnable reports whether RegADCControl's ADC_EN bit is currently
// clear, i.e. whether the one approved read-modify-write (see
// ADCEnableWrite) is actually necessary right now.
func NeedsADCEnable(regADCControl byte) bool { return regADCControl&ADCEnableBit == 0 }

// ADCEnableWrite returns the exact byte to write back to RegADCControl to
// set only ADC_EN, preserving every other bit -- the caller must have just
// read current and confirmed NeedsADCEnable(current) first.
func ADCEnableWrite(current byte) byte { return current | ADCEnableBit }

// RawRegisters holds every raw register byte Decode needs. Two-byte ADC
// registers are (highByte, lowByte) per the reference driver's own
// big-endian combine step.
type RawRegisters struct {
	MinimalSystemVoltage             byte // REG00
	ChargeVoltageHi, ChargeVoltageLo byte // REG01/02
	ChargeCurrentHi, ChargeCurrentLo byte // REG03/04
	InputCurrentHi, InputCurrentLo   byte // REG06/07
	RechargeControl                  byte // REG0A
	ChargerControl1                  byte // REG10
	ChargerControl5                  byte // REG14
	ChargerStatus0                   byte // REG1B
	ChargerStatus1                   byte // REG1C
	ChargerStatus2                   byte // REG1D
	ADCControl                       byte // REG2E
	IBUSHi, IBUSLo                   byte // REG31/32
	IBATHi, IBATLo                   byte // REG33/34
	VBUSHi, VBUSLo                   byte // REG35/36
	VBATHi, VBATLo                   byte // REG3B/3C
	TDIEHi, TDIELo                   byte // REG41/42
}

// Decode turns a raw register snapshot into normalized Telemetry. Pure
// function, no I/O -- see cmd/mupibox-system-agent for the actual I2C
// reads that produce a RawRegisters value.
func Decode(raw RawRegisters) Telemetry {
	return Telemetry{
		BatteryVoltageMV:       int(uint16FromBytes(raw.VBATHi, raw.VBATLo)),
		BatteryCurrentMA:       int16TwosComplement(uint16FromBytes(raw.IBATHi, raw.IBATLo)),
		InputVoltageMV:         int(uint16FromBytes(raw.VBUSHi, raw.VBUSLo)),
		InputCurrentMA:         int16TwosComplement(uint16FromBytes(raw.IBUSHi, raw.IBUSLo)),
		TemperatureC:           float64(int16TwosComplement(uint16FromBytes(raw.TDIEHi, raw.TDIELo))) * 0.5,
		ChargeState:            DecodeChargeState(raw.ChargerStatus1),
		BatteryPresent:         raw.ChargerStatus2&0x01 != 0,
		ExternalPowerPresent:   raw.ChargerStatus0&0x08 != 0, // PG_STAT
		ACPresent:              raw.ChargerStatus0&0x06 != 0, // AC1_PRESENT_STAT | AC2_PRESENT_STAT
		VBUSPresent:            raw.ChargerStatus0&0x01 != 0,
		WatchdogTimeoutStage:   DecodeWatchdogTimeout(raw.ChargerControl1),
		WatchdogExpired:        raw.ChargerStatus0&0x20 != 0, // WD_STAT
		CellCount:              DecodeCellCount(raw.RechargeControl),
		ADCEnabled:             !NeedsADCEnable(raw.ADCControl),
		MinimalSystemVoltageMV: DecodeMinimalSystemVoltage(raw.MinimalSystemVoltage),
		// VREG[10:0] and ICHG[8:0]: the upper bits are reserved (a MuPiHAT
		// read ICHG 0x20C8, i.e. 2000 mA, which unmasked showed 83920 mA).
		ChargeVoltageLimitMV:   int(uint16FromBytes(raw.ChargeVoltageHi, raw.ChargeVoltageLo)&0x07FF) * 10,
		ChargeCurrentLimitMA:   int(uint16FromBytes(raw.ChargeCurrentHi, raw.ChargeCurrentLo)&0x01FF) * 10,
		InputCurrentLimitMA:    DecodeInputCurrentLimit(raw.InputCurrentHi, raw.InputCurrentLo),
		InputCurrentRegulating: raw.ChargerStatus0&inputCurrentRegulating != 0,
		IBATDischargeSensing:   raw.ChargerControl5&IBATSensingBit != 0,
	}
}

func DecodeCellCount(reg0A byte) int {
	return int((reg0A>>6)&0x03) + 1
}

func EncodeCellCount(reg0A byte, cells int) byte {
	if cells < 1 || cells > 4 {
		return reg0A
	}
	return (reg0A & 0x3F) | byte((cells-1)<<6)
}

func DecodeMinimalSystemVoltage(reg00 byte) int {
	return 2500 + int(reg00&0x3F)*250
}

// BatteryPercent computes a piecewise-linear state of charge between the
// configured profile thresholds (v0 <= v25 <= v50 <= v75 <= v100, in mV),
// interpolating between the two straddling points -- an improvement over
// the reference driver's own crude 5-bucket comparison (see docs/mupihat.md
// and the Phase 3/4 research notes: the BQ25792 has no fuel-gauge output of
// its own, only the raw battery voltage). Returns false if the profile is
// degenerate (all thresholds equal, division by zero) rather than a
// fabricated percentage.
func BatteryPercent(voltageMV, v0, v25, v50, v75, v100 int) (int, bool) {
	points := []struct{ voltage, percent int }{{v0, 0}, {v25, 25}, {v50, 50}, {v75, 75}, {v100, 100}}
	if voltageMV <= points[0].voltage {
		return 0, true
	}
	if voltageMV >= points[len(points)-1].voltage {
		return 100, true
	}
	for i := 1; i < len(points); i++ {
		if voltageMV > points[i].voltage {
			continue
		}
		lower, upper := points[i-1], points[i]
		span := upper.voltage - lower.voltage
		if span <= 0 {
			return 0, false
		}
		fraction := float64(voltageMV-lower.voltage) / float64(span)
		percent := float64(lower.percent) + fraction*float64(upper.percent-lower.percent)
		return int(percent + 0.5), true
	}
	return 0, false
}
