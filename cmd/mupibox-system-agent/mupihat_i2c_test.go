package main

import (
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"mupibox/internal/mupihat"
)

type fakeChargerBus struct {
	failRead1              map[byte][]error // consumed one per read
	wordWrites             int
	failWordWrite          error
	failRead2              map[byte]error
	regs                   map[byte]byte
	ignoreWrite            map[byte]int
	iindpmCeilingMA        int // ILIM_HIZ pin clamp: higher IINDPM writes are ignored
	resetCount             int
	resetCell              byte
	autoClearADCAfterWrite bool
	adcPostWriteReads      int
	adcWritten             bool
}

func newFakeChargerBus() *fakeChargerBus {
	return &fakeChargerBus{
		regs: map[byte]byte{
			mupihat.RegMinimalSystemVoltage:   0x12,
			mupihat.RegChargeVoltageLimit:     0x03,
			mupihat.RegChargeVoltageLimit + 1: 0x48,
			mupihat.RegTerminationControl:     0x05,
			mupihat.RegRechargeControl:        0x63,
			mupihat.RegChargerControl0:        0xA2,
			mupihat.RegADCControl:             0xB0,
			mupihat.RegInputCurrentLimit:      0x00,
			mupihat.RegInputCurrentLimit + 1:  0xE0, // 2240 mA, as read on the real box
		},
		ignoreWrite: map[byte]int{},
		resetCell:   0x63,
	}
}
func (f *fakeChargerBus) read1(reg byte) (byte, error) {
	if errs := f.failRead1[reg]; len(errs) > 0 {
		f.failRead1[reg] = errs[1:]
		return 0, errs[0]
	}
	if reg == mupihat.RegADCControl && f.adcWritten && f.autoClearADCAfterWrite {
		f.adcPostWriteReads++
		if f.adcPostWriteReads >= 2 {
			f.regs[reg] &^= mupihat.ADCEnableBit
		}
	}
	return f.regs[reg], nil
}

func (f *fakeChargerBus) read2(reg byte) (byte, byte, error) {
	if err := f.failRead2[reg]; err != nil {
		return 0, 0, err
	}
	return f.regs[reg], f.regs[reg+1], nil
}

func (f *fakeChargerBus) writeRegisterWord(reg, hi, lo byte) error {
	f.wordWrites++
	if f.failWordWrite != nil {
		return f.failWordWrite
	}
	if f.ignoreWrite[reg] > 0 {
		f.ignoreWrite[reg]--
		return nil
	}
	if reg == mupihat.RegInputCurrentLimit && f.iindpmCeilingMA > 0 && mupihat.DecodeInputCurrentLimit(hi, lo) > f.iindpmCeilingMA {
		return nil
	}
	f.regs[reg] = hi
	f.regs[reg+1] = lo
	return nil
}

func (f *fakeChargerBus) writeRegister(reg, value byte) error {
	if f.ignoreWrite[reg] > 0 {
		f.ignoreWrite[reg]--
		return nil
	}
	if reg == mupihat.RegTerminationControl && value&mupihat.RegisterResetBit != 0 {
		f.resetCount++
		f.regs[mupihat.RegTerminationControl] = 0x05
		f.regs[mupihat.RegRechargeControl] = f.resetCell
		f.regs[mupihat.RegMinimalSystemVoltage] = 0x12
		f.regs[mupihat.RegChargeVoltageLimit] = 0x03
		f.regs[mupihat.RegChargeVoltageLimit+1] = 0x48
		f.regs[mupihat.RegADCControl] = 0x30
		f.regs[mupihat.RegInputCurrentLimit] = 0x01 // POR 3000 mA = 0x012C
		f.regs[mupihat.RegInputCurrentLimit+1] = 0x2C
		f.autoClearADCAfterWrite = false
		f.adcPostWriteReads = 0
		f.adcWritten = false
		return nil
	}
	f.regs[reg] = value
	if reg == mupihat.RegADCControl {
		f.adcWritten = true
		f.adcPostWriteReads = 0
	}
	return nil
}
func TestWriteRegisterWordVerifiedUsesBigEndian(t *testing.T) {
	bus := newFakeChargerBus()
	if err := writeRegisterWordVerified(bus, mupihat.RegChargeVoltageLimit, 0x033E); err != nil {
		t.Fatal(err)
	}
	if bus.regs[mupihat.RegChargeVoltageLimit] != 0x03 ||
		bus.regs[mupihat.RegChargeVoltageLimit+1] != 0x3E {
		t.Fatalf("word write byte order wrong: %02X %02X",
			bus.regs[mupihat.RegChargeVoltageLimit],
			bus.regs[mupihat.RegChargeVoltageLimit+1])
	}
}

func TestEnsureCellCountCorrectsFourSToTwoSAndPreservesLowerBits(t *testing.T) {
	bus := newFakeChargerBus()
	bus.regs[mupihat.RegRechargeControl] = 0xE3
	changed, err := ensureCellCount(bus, 2)
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("expected CELL correction")
	}
	if got := bus.regs[mupihat.RegRechargeControl]; got != 0x63 {
		t.Fatalf("REG0A = 0x%02X, want 0x63", got)
	}
}
func TestPrepareMuPiHATSoftResetsWhenADCWriteDoesNotStick(t *testing.T) {
	bus := newFakeChargerBus()
	bus.regs[mupihat.RegADCControl] = 0x78
	bus.ignoreWrite[mupihat.RegADCControl] = 1

	recovered, reason, err := prepareMuPiHATWithGuard(bus, 2, newChargerResetGuard())
	if err != nil {
		t.Fatal(err)
	}
	if !recovered || reason != "adc_enable_soft_reset" {
		t.Fatalf("unexpected recovery result: recovered=%v reason=%q", recovered, reason)
	}
	if bus.resetCount != 1 {
		t.Fatalf("soft reset count=%d, want 1", bus.resetCount)
	}
	if got := bus.regs[mupihat.RegADCControl]; got != 0xB0 {
		t.Fatalf("ADC control=0x%02X, want 0xB0", got)
	}
	if got := mupihat.DecodeCellCount(bus.regs[mupihat.RegRechargeControl]); got != 2 {
		t.Fatalf("CELL=%dS after recovery, want 2S", got)
	}
}

func TestPrepareMuPiHATDisablesChargingIfCellCorrectionStillFails(t *testing.T) {
	bus := newFakeChargerBus()
	bus.regs[mupihat.RegRechargeControl] = 0xE3
	bus.resetCell = 0xE3
	bus.ignoreWrite[mupihat.RegRechargeControl] = 2

	recovered, reason, err := prepareMuPiHATWithGuard(bus, 2, newChargerResetGuard())
	if err == nil {
		t.Fatal("expected persistent CELL correction failure")
	}
	if !recovered || reason != "cell_correction_soft_reset" {
		t.Fatalf("unexpected recovery result: recovered=%v reason=%q err=%v", recovered, reason, err)
	}
	if bus.regs[mupihat.RegChargerControl0]&mupihat.ChargerEnableBit != 0 {
		t.Fatalf("EN_CHG remained set after unsafe CELL failure: REG0F=0x%02X", bus.regs[mupihat.RegChargerControl0])
	}
}

func TestPrepareMuPiHATRecoversOneShotADCThatClearsAfterSettling(t *testing.T) {
	bus := newFakeChargerBus()
	bus.regs[mupihat.RegADCControl] = 0x78
	bus.autoClearADCAfterWrite = true

	recovered, reason, err := prepareMuPiHATWithGuard(bus, 2, newChargerResetGuard())
	if err != nil {
		t.Fatal(err)
	}
	if !recovered || reason != "adc_enable_soft_reset" {
		t.Fatalf("unexpected recovery result: recovered=%v reason=%q", recovered, reason)
	}
	if bus.resetCount != 1 {
		t.Fatalf("soft reset count=%d, want 1", bus.resetCount)
	}
	if got := bus.regs[mupihat.RegADCControl]; got != 0xB0 {
		t.Fatalf("ADC control=0x%02X, want 0xB0", got)
	}
	if got := mupihat.DecodeCellCount(bus.regs[mupihat.RegRechargeControl]); got != 2 {
		t.Fatalf("CELL=%dS after recovery, want 2S", got)
	}
}

func TestPrepareMuPiHATNeverSoftResetsTwiceInOneCycle(t *testing.T) {
	bus := newFakeChargerBus()
	bus.regs[mupihat.RegRechargeControl] = 0xE3
	bus.ignoreWrite[mupihat.RegRechargeControl] = 1
	bus.ignoreWrite[mupihat.RegADCControl] = 1

	recovered, reason, err := prepareMuPiHATWithGuard(bus, 2, newChargerResetGuard())
	if err == nil {
		t.Fatal("expected ADC recovery failure after the first soft reset")
	}
	if !recovered || reason != "cell_correction_soft_reset" {
		t.Fatalf("unexpected recovery result: recovered=%v reason=%q err=%v", recovered, reason, err)
	}
	if bus.resetCount != 1 {
		t.Fatalf("soft reset count=%d, want exactly 1", bus.resetCount)
	}
}

func TestAutomaticSoftResetCooldownSuppressesRepeatedRecovery(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	guard := newChargerResetGuard()
	guard.now = func() time.Time { return now }

	first := newFakeChargerBus()
	first.regs[mupihat.RegADCControl] = 0x78
	first.ignoreWrite[mupihat.RegADCControl] = 1
	if _, _, err := prepareMuPiHATWithGuard(first, 2, guard); err != nil {
		t.Fatal(err)
	}
	if first.resetCount != 1 {
		t.Fatalf("first soft reset count=%d, want 1", first.resetCount)
	}

	now = now.Add(5 * time.Second)
	second := newFakeChargerBus()
	second.regs[mupihat.RegADCControl] = 0x78
	second.ignoreWrite[mupihat.RegADCControl] = 1
	if _, _, err := prepareMuPiHATWithGuard(second, 2, guard); err == nil || !strings.Contains(err.Error(), "cooldown") {
		t.Fatalf("expected cooldown error, got %v", err)
	}
	if second.resetCount != 0 {
		t.Fatalf("second soft reset count=%d during cooldown, want 0", second.resetCount)
	}
}

func TestManualSoftResetBypassesAutomaticCooldownAndRestartsIt(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	guard := newChargerResetGuard()
	guard.now = func() time.Time { return now }
	bus := newFakeChargerBus()

	if err := guard.automaticSoftReset(bus); err != nil {
		t.Fatal(err)
	}
	now = now.Add(5 * time.Second)
	if err := guard.manualSoftReset(bus); err != nil {
		t.Fatal(err)
	}
	if bus.resetCount != 2 {
		t.Fatalf("manual soft reset should bypass cooldown; count=%d, want 2", bus.resetCount)
	}
	now = now.Add(5 * time.Second)
	if err := guard.automaticSoftReset(bus); err == nil || !strings.Contains(err.Error(), "cooldown") {
		t.Fatalf("manual reset should restart automatic cooldown, got %v", err)
	}
}

func newLimitGuard(now *time.Time) *inputLimitGuard {
	return &inputLimitGuard{now: func() time.Time { return *now }}
}

func TestInputLimitWritesEachProfileAtomicallyAndVerifies(t *testing.T) {
	want := map[int][2]byte{1790: {0x00, 0xB3}, 2200: {0x00, 0xDC}, 2700: {0x01, 0x0E}}
	for _, mA := range []int{1790, 2200, 2700} {
		now := time.Unix(1_700_000_000, 0)
		bus := newFakeChargerBus()
		applied, err := newLimitGuard(&now).apply(bus, mA)
		if err != nil || !applied {
			t.Fatalf("%d mA: applied=%v err=%v", mA, applied, err)
		}
		if bus.regs[mupihat.RegInputCurrentLimit] != want[mA][0] || bus.regs[mupihat.RegInputCurrentLimit+1] != want[mA][1] {
			t.Fatalf("%d mA: REG06/07 = %02X %02X, want %02X %02X", mA,
				bus.regs[mupihat.RegInputCurrentLimit], bus.regs[mupihat.RegInputCurrentLimit+1], want[mA][0], want[mA][1])
		}
		if bus.wordWrites != 1 {
			t.Fatalf("%d mA: IINDPM must be one atomic transaction, got %d", mA, bus.wordWrites)
		}
	}
}

func TestInputLimitIsIdempotentAndTouchesOnlyIINDPM(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	guard := newLimitGuard(&now)
	bus := newFakeChargerBus()
	before := map[byte]byte{}
	for reg, value := range bus.regs {
		before[reg] = value
	}
	if applied, err := guard.apply(bus, 2200); err != nil || !applied {
		t.Fatalf("first apply: %v %v", applied, err)
	}
	if applied, err := guard.apply(bus, 2200); err != nil || applied {
		t.Fatalf("second apply must be a pure read: applied=%v err=%v", applied, err)
	}
	if bus.wordWrites != 1 {
		t.Fatalf("expected exactly one write, got %d", bus.wordWrites)
	}
	for reg, value := range before {
		if reg == mupihat.RegInputCurrentLimit || reg == mupihat.RegInputCurrentLimit+1 {
			continue
		}
		if bus.regs[reg] != value {
			t.Fatalf("register 0x%02X changed from 0x%02X to 0x%02X", reg, value, bus.regs[reg])
		}
	}
	for reg := range bus.regs {
		if _, existed := before[reg]; !existed && reg != mupihat.RegInputCurrentLimit && reg != mupihat.RegInputCurrentLimit+1 {
			t.Fatalf("unexpected write to register 0x%02X", reg)
		}
	}
}

func TestInputLimitUnmanagedOrUnsupportedValuesNeverWrite(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	bus := newFakeChargerBus()
	if applied, err := newLimitGuard(&now).apply(bus, 0); applied || err != nil {
		t.Fatalf("0 means unmanaged: applied=%v err=%v", applied, err)
	}
	for _, mA := range []int{100, 1000, 2100, 2240, 3000, 3300, -1790} {
		if _, err := newLimitGuard(&now).apply(bus, mA); err == nil {
			t.Fatalf("%d mA must be refused", mA)
		}
	}
	if bus.wordWrites != 0 {
		t.Fatalf("no write expected, got %d", bus.wordWrites)
	}
}

func TestInputLimitNotAppliedWithoutBatteryProfile(t *testing.T) {
	if got := inputLimitFor(0, 1790); got != 0 {
		t.Fatalf("USB-C mode (no battery) must never be capped, got %d", got)
	}
	if got := inputLimitFor(2, 1790); got != 1790 {
		t.Fatalf("2S battery profile keeps the limit, got %d", got)
	}
}

func TestInputLimitWriteFailureIsReportedAndBacksOff(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	guard := newLimitGuard(&now)
	bus := newFakeChargerBus()
	bus.failWordWrite = errors.New("remote I/O error")
	if _, err := guard.apply(bus, 2700); err == nil || !strings.Contains(err.Error(), "write IINDPM") {
		t.Fatalf("want write error, got %v", err)
	}
	if bus.wordWrites != 1 {
		t.Fatalf("writes = %d", bus.wordWrites)
	}
	now = now.Add(10 * time.Second)
	if _, err := guard.apply(bus, 2700); err == nil || !strings.Contains(err.Error(), "retrying after") {
		t.Fatalf("expected backoff message, got %v", err)
	}
	if bus.wordWrites != 1 {
		t.Fatalf("backoff must not write again, got %d writes", bus.wordWrites)
	}
	bus.failWordWrite = nil
	now = now.Add(21 * time.Second)
	if applied, err := guard.apply(bus, 2700); err != nil || !applied {
		t.Fatalf("retry after backoff should succeed: %v %v", applied, err)
	}
}

func TestInputLimitReadbackMismatchIsAnError(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	bus := newFakeChargerBus()
	bus.ignoreWrite[mupihat.RegInputCurrentLimit] = 1 // chip silently drops the write
	_, err := newLimitGuard(&now).apply(bus, 2200)
	if err == nil || !strings.Contains(err.Error(), "mismatch") || !strings.Contains(err.Error(), "2240") {
		t.Fatalf("want a mismatch error naming the chip value, got %v", err)
	}
}

func TestInputLimitUnreachableChargerIsAnErrorNotAPanic(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	bus := newFakeChargerBus()
	bus.failRead2 = map[byte]error{mupihat.RegInputCurrentLimit: errors.New("no device")}
	if _, err := newLimitGuard(&now).apply(bus, 1790); err == nil || !strings.Contains(err.Error(), "read IINDPM") {
		t.Fatalf("got %v", err)
	}
}

func TestInputLimitIsReappliedAfterSoftResetAndWatchdogFallback(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	limit := newLimitGuard(&now)
	reset := newChargerResetGuard()
	reset.now = func() time.Time { return now }
	bus := newFakeChargerBus()

	// Boot: chip sits at its own 2240 mA, NG wants Safe.
	if _, err := telemetryFromBus(bus, 2, 1790, reset, limit); err != nil {
		t.Fatal(err)
	}
	if got := bus.regs[mupihat.RegInputCurrentLimit+1]; got != 0xB3 {
		t.Fatalf("limit not applied at start: 0x%02X", got)
	}

	// Charger watchdog expired and the chip fell back to the 3000 mA POR value.
	bus.regs[mupihat.RegInputCurrentLimit], bus.regs[mupihat.RegInputCurrentLimit+1] = 0x01, 0x2C
	telemetry, err := telemetryFromBus(bus, 2, 1790, reset, limit)
	if err != nil {
		t.Fatal(err)
	}
	if !telemetry.InputCurrentLimitApplied || telemetry.InputCurrentLimitMA != 1790 {
		t.Fatalf("limit not restored after fallback: applied=%v limit=%d", telemetry.InputCurrentLimitApplied, telemetry.InputCurrentLimitMA)
	}

	// Soft reset inside the same cycle (ADC_EN will not stick) resets IINDPM to POR; it must come back.
	now = now.Add(2 * time.Minute)
	bus.ignoreWrite[mupihat.RegADCControl] = 1
	bus.regs[mupihat.RegADCControl] = 0x30
	telemetry, err = telemetryFromBus(bus, 2, 1790, reset, limit)
	if err != nil {
		t.Fatal(err)
	}
	if bus.resetCount != 1 || !telemetry.RecoveryPerformed {
		t.Fatalf("test setup: expected one recovery reset, count=%d", bus.resetCount)
	}
	if telemetry.InputCurrentLimitMA != 1790 || !telemetry.InputCurrentLimitApplied {
		t.Fatalf("limit not re-applied after soft reset: %d applied=%v", telemetry.InputCurrentLimitMA, telemetry.InputCurrentLimitApplied)
	}
}

func TestTelemetrySurvivesInputLimitFailureAndReportsIt(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	bus := newFakeChargerBus()
	bus.failWordWrite = errors.New("remote I/O error")
	telemetry, err := telemetryFromBus(bus, 2, 2700, newChargerResetGuard(), newLimitGuard(&now))
	if err != nil {
		t.Fatalf("battery telemetry must survive a refused limit write: %v", err)
	}
	if telemetry.InputCurrentTargetMA != 2700 || telemetry.InputCurrentLimitApplied || telemetry.InputCurrentLimitError == "" {
		t.Fatalf("status = %+v", telemetry)
	}
	if telemetry.InputCurrentLimitMA != 2240 {
		t.Fatalf("telemetry must show the value the chip really holds, got %d", telemetry.InputCurrentLimitMA)
	}
}

func TestTelemetryDoesNotTouchLimitWhenUnmanaged(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	bus := newFakeChargerBus()
	telemetry, err := telemetryFromBus(bus, 2, 0, newChargerResetGuard(), newLimitGuard(&now))
	if err != nil {
		t.Fatal(err)
	}
	if bus.wordWrites != 0 || telemetry.InputCurrentLimitMA != 2240 || telemetry.InputCurrentTargetMA != 0 {
		t.Fatalf("unmanaged limit must stay untouched: writes=%d limit=%d", bus.wordWrites, telemetry.InputCurrentLimitMA)
	}
}

func TestInputLimitAboveBoardClampIsReportedAndLoggedOnce(t *testing.T) {
	var logs strings.Builder
	log.SetOutput(&logs)
	defer log.SetOutput(os.Stderr)

	now := time.Unix(1_700_000_000, 0)
	guard := newLimitGuard(&now)
	bus := newFakeChargerBus()
	bus.iindpmCeilingMA = 2240
	if applied, err := guard.apply(bus, 2200); err != nil || !applied {
		t.Fatalf("2200 is below the clamp and must be applied: %v %v", applied, err)
	}
	for attempt := 0; attempt < 3; attempt++ {
		applied, err := guard.apply(bus, 2700)
		if applied || err == nil || !strings.Contains(err.Error(), "wrote 2700 mA, chip holds 2200 mA") || !strings.Contains(err.Error(), "ILIM_HIZ") {
			t.Fatalf("attempt %d: want clamp error, applied=%v err=%v", attempt, applied, err)
		}
		now = now.Add(inputLimitRetryBackoff + time.Second) // every attempt really retries the write
	}
	if got := mupihat.DecodeInputCurrentLimit(bus.regs[mupihat.RegInputCurrentLimit], bus.regs[mupihat.RegInputCurrentLimit+1]); got != 2200 {
		t.Fatalf("a refused write must leave the previous limit in force, got %d mA", got)
	}
	if n := strings.Count(logs.String(), "2700 mA not applied"); n != 1 {
		t.Fatalf("a permanently refused limit must be logged once, got %d lines:\n%s", n, logs.String())
	}
}

func TestEnsureIBATSensingSetsOnlyENIBAT(t *testing.T) {
	bus := newFakeChargerBus()
	bus.regs[mupihat.RegChargerControl5] = 0x96 // SFET_PRESENT, IBAT_REG, EN_IINDPM, EN_BATOC kept
	changed, err := ensureIBATSensing(bus)
	if err != nil || !changed || bus.regs[mupihat.RegChargerControl5] != 0xB6 {
		t.Fatalf("changed=%v err=%v REG14=0x%02X, want 0xB6", changed, err, bus.regs[mupihat.RegChargerControl5])
	}
	if changed, err := ensureIBATSensing(bus); changed || err != nil {
		t.Fatalf("second call wrote again: %v %v", changed, err)
	}
	bus.regs[mupihat.RegChargerControl5] = 0x00
	bus.ignoreWrite[mupihat.RegChargerControl5] = 1
	if _, err := ensureIBATSensing(bus); err == nil {
		t.Fatal("an ignored write must fail the read-back")
	}
}

func TestTelemetryEnablesIBATSensingOnlyWithBatteryProfile(t *testing.T) {
	bus := newFakeChargerBus()
	if _, err := telemetryFromBus(bus, 0, 0, newChargerResetGuard(), &inputLimitGuard{}); err != nil {
		t.Fatal(err)
	}
	if bus.regs[mupihat.RegChargerControl5]&mupihat.IBATSensingBit != 0 {
		t.Fatal("USB-C mode (no battery profile) must not write REG14")
	}
	telemetry, err := telemetryFromBus(bus, 2, 0, newChargerResetGuard(), &inputLimitGuard{})
	if err != nil || !telemetry.IBATDischargeSensing {
		t.Fatalf("battery profile: sensing=%v err=%v", telemetry.IBATDischargeSensing, err)
	}
}

// A bus glitch is not a wrong setting: no REG_RST, no fail-safe (.110 reset
// its charger every few minutes and once switched charging off this way).
func TestPrepareMuPiHATTreatsBusErrorsAsTransient(t *testing.T) {
	for _, reg := range []byte{mupihat.RegRechargeControl, mupihat.RegADCControl} {
		for _, busErr := range []error{unix.EIO, unix.EREMOTEIO} {
			bus := newFakeChargerBus()
			wrapped := fmt.Errorf("select register 0x%02X: %w", reg, &os.PathError{Op: "write", Path: "/dev/i2c-1", Err: busErr})
			bus.failRead1 = map[byte][]error{reg: {wrapped}}
			_, _, err := prepareMuPiHATWithGuard(bus, 2, newChargerResetGuard())
			if err == nil || !isBusError(err) {
				t.Fatalf("reg 0x%02X %v: err = %v, want the bus error", reg, busErr, err)
			}
			if bus.resetCount != 0 {
				t.Fatalf("reg 0x%02X %v: %d charger resets on a bus glitch", reg, busErr, bus.resetCount)
			}
			if bus.regs[mupihat.RegChargerControl0]&mupihat.ChargerEnableBit == 0 {
				t.Fatalf("reg 0x%02X %v: charging switched off on a bus glitch", reg, busErr)
			}
		}
	}
}

func TestPrepareMuPiHATReenablesChargingOnceCellIsVerified(t *testing.T) {
	bus := newFakeChargerBus()
	bus.regs[mupihat.RegChargerControl0] = 0x82 // EN_CHG cleared by an earlier fail-safe
	if _, _, err := prepareMuPiHATWithGuard(bus, 2, newChargerResetGuard()); err != nil {
		t.Fatal(err)
	}
	if bus.regs[mupihat.RegChargerControl0] != 0xA2 {
		t.Fatalf("REG0F = 0x%02X, want 0xA2", bus.regs[mupihat.RegChargerControl0])
	}
	// USB-C mode (no battery profile) leaves REG0F alone.
	bus.regs[mupihat.RegChargerControl0] = 0x82
	if _, _, err := prepareMuPiHATWithGuard(bus, 0, newChargerResetGuard()); err != nil {
		t.Fatal(err)
	}
	if bus.regs[mupihat.RegChargerControl0] != 0x82 {
		t.Fatalf("USB-C mode wrote REG0F: 0x%02X", bus.regs[mupihat.RegChargerControl0])
	}
}

func TestEnsureWatchdogDisabledKeepsOtherBits(t *testing.T) {
	bus := newFakeChargerBus()
	bus.regs[mupihat.RegChargerControl1] = 0x35 // VAC_OVP=11, WATCHDOG=101 (40 s)
	changed, err := ensureWatchdogDisabled(bus)
	if err != nil || !changed || bus.regs[mupihat.RegChargerControl1] != 0x30 {
		t.Fatalf("changed=%v err=%v REG10=0x%02X, want 0x30", changed, err, bus.regs[mupihat.RegChargerControl1])
	}
	if changed, err := ensureWatchdogDisabled(bus); changed || err != nil {
		t.Fatalf("second call wrote again: %v %v", changed, err)
	}
}

func TestTelemetryDisablesWatchdogOnlyWithBatteryProfile(t *testing.T) {
	bus := newFakeChargerBus()
	bus.regs[mupihat.RegChargerControl1] = 0x05
	if _, err := telemetryFromBus(bus, 0, 0, newChargerResetGuard(), &inputLimitGuard{}); err != nil {
		t.Fatal(err)
	}
	if bus.regs[mupihat.RegChargerControl1] != 0x05 {
		t.Fatal("USB-C mode (no battery profile) must not write REG10")
	}
	telemetry, err := telemetryFromBus(bus, 2, 0, newChargerResetGuard(), &inputLimitGuard{})
	if err != nil || telemetry.WatchdogTimeoutStage != mupihat.WatchdogDisabled {
		t.Fatalf("battery profile: watchdog %v err=%v", telemetry.WatchdogTimeoutStage, err)
	}
}
