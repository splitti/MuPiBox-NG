package main

import (
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"mupibox/internal/mupihat"
)

// i2cDevicePath/bq25792Address match the reference driver (see
// internal/mupihat's package doc): MuPiHAT V3.x wires the BQ25792 to the
// Pi's i2c-1 bus at the chip's fixed address 0x6b.
const i2cDevicePath = "/dev/i2c-1"
const bq25792Address = 0x6b

const chargerSoftResetCooldown = 60 * time.Second

type chargerResetGuard struct {
	mu        sync.Mutex
	lastReset time.Time
	now       func() time.Time
}

func newChargerResetGuard() *chargerResetGuard {
	return &chargerResetGuard{now: time.Now}
}

var defaultChargerResetGuard = newChargerResetGuard()
var chargerI2CMu sync.Mutex

func (g *chargerResetGuard) automaticSoftReset(bus chargerBus) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	if !g.lastReset.IsZero() {
		elapsed := now.Sub(g.lastReset)
		if elapsed < chargerSoftResetCooldown {
			remaining := (chargerSoftResetCooldown - elapsed).Round(time.Second)
			return fmt.Errorf("automatic charger soft reset suppressed by %s cooldown (%s remaining)", chargerSoftResetCooldown, remaining)
		}
	}
	// Count attempts, not only successful resets, so a broken I2C device cannot
	// be hammered with REG_RST every few seconds.
	g.lastReset = now
	return softResetCharger(bus)
}

func (g *chargerResetGuard) manualSoftReset(bus chargerBus) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	// An explicit admin action intentionally bypasses the automatic cooldown,
	// but starts a fresh cooldown for subsequent automatic recovery attempts.
	g.lastReset = g.now()
	return softResetCharger(bus)
}

// ioctlI2CSlave is Linux's I2C_SLAVE ioctl request number (uapi
// linux/i2c-dev.h) -- not exported by golang.org/x/sys/unix, so it is
// reproduced here as the well-known, stable kernel UAPI constant it is.
const ioctlI2CSlave = 0x0703

// i2cBus is a minimal read/write-register wrapper over Linux's i2c-dev
// character device: write the register address, then read back the
// register's bytes. This is the standard, simple i2c-dev access pattern
// (not a true SMBus block-read ioctl) and works for register-mapped
// devices like the BQ25792.
type i2cBus struct{ file *os.File }

func openI2CBus(path string, addr int) (*i2cBus, error) {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	if err := unix.IoctlSetInt(int(f.Fd()), ioctlI2CSlave, addr); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("select i2c address 0x%02X: %w", addr, err)
	}
	return &i2cBus{file: f}, nil
}

func (b *i2cBus) Close() error { return b.file.Close() }

func (b *i2cBus) readRegister(reg byte, n int) ([]byte, error) {
	if _, err := b.file.Write([]byte{reg}); err != nil {
		return nil, fmt.Errorf("select register 0x%02X: %w", reg, err)
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(b.file, buf); err != nil {
		return nil, fmt.Errorf("read register 0x%02X: %w", reg, err)
	}
	return buf, nil
}

func (b *i2cBus) writeRegister(reg, value byte) error {
	if _, err := b.file.Write([]byte{reg, value}); err != nil {
		return fmt.Errorf("write register 0x%02X: %w", reg, err)
	}
	return nil
}

// writeRegisterWord writes a 16-bit register pair in ONE I2C transaction
// (register pointer, MSB, LSB with the chip's address auto-increment), like the
// Linux bq257xx driver. Two separate byte writes would briefly expose a mixed
// value -- e.g. 2700 mA -> 1790 mA passes through 140 mA after the first byte.
func (b *i2cBus) writeRegisterWord(reg, hi, lo byte) error {
	if _, err := b.file.Write([]byte{reg, hi, lo}); err != nil {
		return fmt.Errorf("write register pair 0x%02X: %w", reg, err)
	}
	return nil
}

func (b *i2cBus) read1(reg byte) (byte, error) {
	data, err := b.readRegister(reg, 1)
	if err != nil {
		return 0, err
	}
	return data[0], nil
}

func (b *i2cBus) read2(reg byte) (hi, lo byte, err error) {
	data, err := b.readRegister(reg, 2)
	if err != nil {
		return 0, 0, err
	}
	return data[0], data[1], nil
}

type chargerBus interface {
	read1(reg byte) (byte, error)
	read2(reg byte) (hi, lo byte, err error)
	writeRegister(reg, value byte) error
	writeRegisterWord(reg, hi, lo byte) error
}

func writeRegisterVerified(bus chargerBus, reg, value byte) error {
	if err := bus.writeRegister(reg, value); err != nil {
		return err
	}
	got, err := bus.read1(reg)
	if err != nil {
		return fmt.Errorf("verify register 0x%02X: %w", reg, err)
	}
	if got != value {
		return fmt.Errorf("verify register 0x%02X: wrote 0x%02X, chip holds 0x%02X", reg, value, got)
	}
	return nil
}

// writeRegisterWordVerified encodes BQ25792 word registers big-endian: the
// lower address receives the MSB, matching the chip's read layout. The pair is
// written atomically (one transaction) and read back.
func writeRegisterWordVerified(bus chargerBus, reg byte, value uint16) error {
	if err := bus.writeRegisterWord(reg, byte(value>>8), byte(value)); err != nil {
		return err
	}
	hi, lo, err := bus.read2(reg)
	if err != nil {
		return fmt.Errorf("verify word register 0x%02X: %w", reg, err)
	}
	got := uint16(hi)<<8 | uint16(lo)
	if got != value {
		return fmt.Errorf("verify word register 0x%02X: wrote 0x%04X, chip holds 0x%04X", reg, value, got)
	}
	return nil
}

func ensureCellCount(bus chargerBus, expectedCells int) (bool, error) {
	if expectedCells == 0 {
		return false, nil
	}
	if expectedCells < 1 || expectedCells > 4 {
		return false, fmt.Errorf("unsupported expected cell count %d", expectedCells)
	}
	current, err := bus.read1(mupihat.RegRechargeControl)
	if err != nil {
		return false, fmt.Errorf("read CELL configuration: %w", err)
	}
	if mupihat.DecodeCellCount(current) == expectedCells {
		return false, nil
	}
	want := mupihat.EncodeCellCount(current, expectedCells)
	log.Printf("MuPiHAT: charger reports %dS, expected %dS; correcting CELL", mupihat.DecodeCellCount(current), expectedCells)
	if err := writeRegisterVerified(bus, mupihat.RegRechargeControl, want); err != nil {
		return false, fmt.Errorf("correct CELL to %dS: %w", expectedCells, err)
	}
	return true, nil
}

func disableChargingFailSafe(bus chargerBus, cause error) error {
	current, err := bus.read1(mupihat.RegChargerControl0)
	if err != nil {
		return fmt.Errorf("%v; additionally failed to read EN_CHG for fail-safe: %w", cause, err)
	}
	want := current &^ mupihat.ChargerEnableBit
	if err := writeRegisterVerified(bus, mupihat.RegChargerControl0, want); err != nil {
		return fmt.Errorf("%v; additionally failed to disable charging: %w", cause, err)
	}
	return fmt.Errorf("%v; charging disabled as fail-safe", cause)
}

func ensureADCEnabled(bus chargerBus) (bool, error) {
	current, err := bus.read1(mupihat.RegADCControl)
	if err != nil {
		return false, fmt.Errorf("read ADC control: %w", err)
	}
	if !mupihat.NeedsADCEnable(current) {
		return false, nil
	}
	if err := writeRegisterVerified(bus, mupihat.RegADCControl, mupihat.ADCEnableWrite(current)); err != nil {
		return false, fmt.Errorf("enable ADC: %w", err)
	}
	// A BQ25792 in one-shot mode can accept ADC_EN immediately and then
	// clear it again after the single conversion. Therefore the immediate
	// write read-back above is not sufficient: verify ADC_EN once more after
	// the conversion/settling window before any ADC value is trusted.
	time.Sleep(150 * time.Millisecond)
	settled, err := bus.read1(mupihat.RegADCControl)
	if err != nil {
		return false, fmt.Errorf("verify ADC after settling: %w", err)
	}
	if mupihat.NeedsADCEnable(settled) {
		return false, fmt.Errorf("ADC_EN cleared again after settling (REG2E=0x%02X)", settled)
	}
	return true, nil
}

func softResetCharger(bus chargerBus) error {
	current, err := bus.read1(mupihat.RegTerminationControl)
	if err != nil {
		return fmt.Errorf("read reset control: %w", err)
	}
	// REG_RST is a command bit: setting it resets charger registers/timers, so
	// an exact immediate read-back of the written byte is not meaningful.
	if err := bus.writeRegister(mupihat.RegTerminationControl, current|mupihat.RegisterResetBit); err != nil {
		return fmt.Errorf("set charger reset: %w", err)
	}
	time.Sleep(100 * time.Millisecond)
	afterReset, err := bus.read1(mupihat.RegTerminationControl)
	if err != nil {
		return fmt.Errorf("read reset control after reset: %w", err)
	}
	if err := bus.writeRegister(mupihat.RegTerminationControl, afterReset&^mupihat.RegisterResetBit); err != nil {
		return fmt.Errorf("clear charger reset: %w", err)
	}
	time.Sleep(100 * time.Millisecond)
	final, err := bus.read1(mupihat.RegTerminationControl)
	if err != nil {
		return fmt.Errorf("verify charger reset: %w", err)
	}
	if final&mupihat.RegisterResetBit != 0 {
		return fmt.Errorf("charger reset bit remained set: 0x%02X", final)
	}
	return nil
}

func verifyPostResetConfiguration(bus chargerBus, expectedCells int) error {
	cell, err := bus.read1(mupihat.RegRechargeControl)
	if err != nil {
		return fmt.Errorf("post-reset verify CELL: %w", err)
	}
	if expectedCells > 0 && mupihat.DecodeCellCount(cell) != expectedCells {
		return fmt.Errorf("post-reset CELL is %dS, expected %dS", mupihat.DecodeCellCount(cell), expectedCells)
	}
	adc, err := bus.read1(mupihat.RegADCControl)
	if err != nil {
		return fmt.Errorf("post-reset verify ADC_EN: %w", err)
	}
	if mupihat.NeedsADCEnable(adc) {
		return fmt.Errorf("post-reset ADC_EN is clear (REG2E=0x%02X)", adc)
	}
	vsysRaw, err := bus.read1(mupihat.RegMinimalSystemVoltage)
	if err != nil {
		return fmt.Errorf("post-reset verify VSYSMIN: %w", err)
	}
	vregHi, vregLo, err := bus.read2(mupihat.RegChargeVoltageLimit)
	if err != nil {
		return fmt.Errorf("post-reset verify VREG: %w", err)
	}
	ichgHi, ichgLo, err := bus.read2(mupihat.RegChargeCurrentLimit)
	if err != nil {
		return fmt.Errorf("post-reset verify ICHG: %w", err)
	}
	iindpmHi, iindpmLo, err := bus.read2(mupihat.RegInputCurrentLimit)
	if err != nil {
		return fmt.Errorf("post-reset verify IINDPM: %w", err)
	}
	vsys := mupihat.DecodeMinimalSystemVoltage(vsysRaw)
	vreg := int((uint16(vregHi)<<8|uint16(vregLo))&0x07FF) * 10 // reserved bits above VREG[10:0]
	ichg := int((uint16(ichgHi)<<8|uint16(ichgLo))&0x01FF) * 10 // and ICHG[8:0]
	iindpm := mupihat.DecodeInputCurrentLimit(iindpmHi, iindpmLo)
	if vsys <= 0 || vreg <= 0 {
		return fmt.Errorf("post-reset charger configuration invalid: VSYSMIN=%dmV VREG=%dmV", vsys, vreg)
	}
	log.Printf("MuPiHAT: post-reset verified CELL=%dS ADC_EN=1 VSYSMIN=%dmV VREG=%dmV ICHG=%dmA IINDPM=%dmA",
		mupihat.DecodeCellCount(cell), vsys, vreg, ichg, iindpm)
	return nil
}

// inputLimitRetryBackoff keeps a charger that refuses the IINDPM write from
// being hammered on every telemetry poll.
const inputLimitRetryBackoff = 30 * time.Second

// inputLimitGuard applies the configured input current limit (IINDPM, REG06/07).
// It is idempotent: when the chip already holds the target it only reads, so
// it is safe to run on every telemetry cycle. That is exactly what keeps the
// value in force after boot, after REG_RST and after the charger's own
// watchdog fell back to its defaults. Only the 9-bit IINDPM field of REG06/07
// is ever written -- never VREG, ICHG, VSYSMIN, CELL or any protection bit.
type inputLimitGuard struct {
	mu           sync.Mutex
	now          func() time.Time
	failedAt     time.Time
	failedTarget int
	failedReason string
}

var defaultInputLimitGuard = &inputLimitGuard{now: time.Now}

func (g *inputLimitGuard) apply(bus chargerBus, targetMA int) (applied bool, err error) {
	if targetMA == 0 {
		return false, nil
	}
	if !mupihat.ValidInputCurrentProfile(targetMA) {
		return false, fmt.Errorf("unsupported input current limit %d mA", targetMA)
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.failedTarget == targetMA && !g.failedAt.IsZero() && g.now().Sub(g.failedAt) < inputLimitRetryBackoff {
		return false, fmt.Errorf("%s (retrying after %s)", g.failedReason, inputLimitRetryBackoff)
	}
	fail := func(cause error) (bool, error) {
		// A limit the chip keeps refusing is retried every backoff period, but
		// only its first occurrence is logged.
		repeated := g.failedTarget == targetMA && g.failedReason == cause.Error()
		g.failedAt, g.failedTarget, g.failedReason = g.now(), targetMA, cause.Error()
		if !repeated {
			log.Printf("MuPiHAT: input current limit %d mA not applied: %v", targetMA, cause)
		}
		return false, cause
	}
	hi, lo, readErr := bus.read2(mupihat.RegInputCurrentLimit)
	if readErr != nil {
		return fail(fmt.Errorf("read IINDPM: %w", readErr))
	}
	current := mupihat.DecodeInputCurrentLimit(hi, lo)
	if current == targetMA {
		g.failedAt, g.failedTarget, g.failedReason = time.Time{}, 0, ""
		return false, nil
	}
	wantHi, wantLo, encErr := mupihat.EncodeInputCurrentLimit(targetMA)
	if encErr != nil {
		return fail(encErr)
	}
	if err := bus.writeRegisterWord(mupihat.RegInputCurrentLimit, wantHi, wantLo); err != nil {
		return fail(fmt.Errorf("write IINDPM: %w", err))
	}
	gotHi, gotLo, verifyErr := bus.read2(mupihat.RegInputCurrentLimit)
	if verifyErr != nil {
		return fail(fmt.Errorf("verify IINDPM: %w", verifyErr))
	}
	if got := mupihat.DecodeInputCurrentLimit(gotHi, gotLo); got != targetMA {
		if got < targetMA {
			// The BQ25792 does not let the host program IINDPM above the clamp
			// set by the board's ILIM_HIZ pin (as long as EN_EXTILIM stays 1,
			// which this code deliberately never touches).
			return fail(fmt.Errorf("IINDPM read-back mismatch: wrote %d mA, chip holds %d mA (the charger refuses values above the board's ILIM_HIZ pin limit)", targetMA, got))
		}
		return fail(fmt.Errorf("IINDPM read-back mismatch: wrote %d mA, chip holds %d mA", targetMA, got))
	}
	g.failedAt, g.failedTarget, g.failedReason = time.Time{}, 0, ""
	log.Printf("MuPiHAT: input current limit IINDPM %d -> %d mA (read back %d mA)", current, targetMA, targetMA)
	return true, nil
}

// isBusError: the I2C transfer itself failed (the chip NACKed or the bus
// glitched), so nothing is known about the register. Such an error must
// never be taken for a wrong CELL or ADC setting: a box with a flaky bus
// (.110) otherwise reset its charger every few minutes and once switched
// charging off for good.
func isBusError(err error) bool {
	return errors.Is(err, unix.EREMOTEIO) || errors.Is(err, unix.EIO)
}

// ensureChargingEnabled undoes the CELL fail-safe once CELL is verified:
// EN_CHG (power-on default 1) is only ever cleared by
// disableChargingFailSafe, and with the right cell count charging is safe.
func ensureChargingEnabled(bus chargerBus) (bool, error) {
	current, err := bus.read1(mupihat.RegChargerControl0)
	if err != nil {
		return false, fmt.Errorf("read EN_CHG: %w", err)
	}
	if current&mupihat.ChargerEnableBit != 0 {
		return false, nil
	}
	if err := writeRegisterVerified(bus, mupihat.RegChargerControl0, current|mupihat.ChargerEnableBit); err != nil {
		return false, fmt.Errorf("re-enable charging: %w", err)
	}
	log.Printf("MuPiHAT: CELL verified, charging re-enabled (REG0F 0x%02X)", current|mupihat.ChargerEnableBit)
	return true, nil
}

func prepareMuPiHATWithGuard(bus chargerBus, expectedCells int, guard *chargerResetGuard) (performed bool, reason string, err error) {
	resetAttempted := false
	resetPerformed := false
	attemptReset := func(recoveryReason string, cause error) error {
		if resetAttempted {
			return fmt.Errorf("%v; charger soft reset already attempted in this telemetry cycle", cause)
		}
		resetAttempted = true
		if resetErr := guard.automaticSoftReset(bus); resetErr != nil {
			return fmt.Errorf("%v; %w", cause, resetErr)
		}
		resetPerformed = true
		performed, reason = true, recoveryReason
		return nil
	}

	cellChanged, cellErr := ensureCellCount(bus, expectedCells)
	if cellErr != nil && isBusError(cellErr) {
		return false, "", cellErr
	}
	if cellErr != nil {
		log.Printf("MuPiHAT: CELL correction did not verify (%v); attempting one charger soft reset", cellErr)
		if resetErr := attemptReset("cell_correction_soft_reset", cellErr); resetErr != nil {
			return performed, reason, disableChargingFailSafe(bus, resetErr)
		}
		if _, retryErr := ensureCellCount(bus, expectedCells); retryErr != nil {
			if isBusError(retryErr) {
				return performed, reason, retryErr
			}
			return performed, reason, disableChargingFailSafe(bus, retryErr)
		}
	} else if cellChanged {
		performed, reason = true, "cell_count_corrected"
	}

	if _, adcErr := ensureADCEnabled(bus); adcErr != nil {
		if isBusError(adcErr) {
			return performed, reason, adcErr
		}
		if resetAttempted {
			return performed, reason, fmt.Errorf("%v; charger soft reset already used in this telemetry cycle", adcErr)
		}
		log.Printf("MuPiHAT: ADC enable did not verify (%v); attempting one charger soft reset", adcErr)
		if resetErr := attemptReset("adc_enable_soft_reset", adcErr); resetErr != nil {
			return performed, reason, resetErr
		}
		// REG_RST reapplies POR-derived CELL/VREG/VSYSMIN, so CELL must always
		// be checked again before trusting any battery/charger telemetry.
		if _, retryErr := ensureCellCount(bus, expectedCells); retryErr != nil {
			if isBusError(retryErr) {
				return performed, reason, retryErr
			}
			return performed, reason, disableChargingFailSafe(bus, retryErr)
		}
		if _, retryErr := ensureADCEnabled(bus); retryErr != nil {
			return performed, reason, retryErr
		}
	}

	if resetPerformed {
		if verifyErr := verifyPostResetConfiguration(bus, expectedCells); verifyErr != nil {
			return performed, reason, verifyErr
		}
	}
	if expectedCells > 0 {
		if _, chgErr := ensureChargingEnabled(bus); chgErr != nil {
			return performed, reason, chgErr
		}
	}
	return performed, reason, nil
}

func prepareMuPiHAT(bus chargerBus, expectedCells int) (performed bool, reason string, err error) {
	return prepareMuPiHATWithGuard(bus, expectedCells, defaultChargerResetGuard)
}

// ensureIBATSensing sets EN_IBAT (REG14 bit 5), preserving the other bits:
// without it IBAT_ADC reads about 0 on battery and the backend cannot
// compensate the load in the battery level. Sensing only -- no charge,
// protection or watchdog setting changes. A chip reset clears it again, so
// every telemetry read checks it.
func ensureIBATSensing(bus chargerBus) (bool, error) {
	current, err := bus.read1(mupihat.RegChargerControl5)
	if err != nil {
		return false, fmt.Errorf("read REG14: %w", err)
	}
	if current&mupihat.IBATSensingBit != 0 {
		return false, nil
	}
	want := current | mupihat.IBATSensingBit
	if err := writeRegisterVerified(bus, mupihat.RegChargerControl5, want); err != nil {
		return false, fmt.Errorf("enable IBAT discharge sensing: %w", err)
	}
	log.Printf("MuPiHAT: enabled IBAT discharge sensing (REG14 0x%02X -> 0x%02X)", current, want)
	return true, nil
}

// ensureWatchdogDisabled clears WATCHDOG[2:0] in REG10 (never sets WD_RST,
// keeps VAC_OVP): an expiring I2C watchdog resets the charger to its
// defaults -- on a MuPiHAT every 40 s, once to CELL 4S -- until the next
// telemetry read corrects it. Switched off, the charger keeps 2S, the input
// limit and EN_IBAT, also when the Pi hangs.
func ensureWatchdogDisabled(bus chargerBus) (bool, error) {
	current, err := bus.read1(mupihat.RegChargerControl1)
	if err != nil {
		return false, fmt.Errorf("read REG10: %w", err)
	}
	if current&mupihat.WatchdogMask == 0 {
		return false, nil
	}
	want := current &^ (mupihat.WatchdogMask | mupihat.WatchdogResetBit)
	if err := writeRegisterVerified(bus, mupihat.RegChargerControl1, want); err != nil {
		return false, fmt.Errorf("disable charger watchdog: %w", err)
	}
	log.Printf("MuPiHAT: charger watchdog switched off (REG10 0x%02X -> 0x%02X)", current, want)
	return true, nil
}

// watchdogErr keeps a refused watchdog write from logging every 15 s.
var watchdogErr string

// ibatSensingErr keeps a refused EN_IBAT write from logging every 15 s.
var ibatSensingErr string

func manualResetMuPiHAT(expectedCells, inputLimitMA int) error {
	chargerI2CMu.Lock()
	defer chargerI2CMu.Unlock()
	if _, err := os.Stat(i2cDevicePath); err != nil {
		return fmt.Errorf("mupihat not reachable: %w", err)
	}
	bus, err := openI2CBus(i2cDevicePath, bq25792Address)
	if err != nil {
		return err
	}
	defer bus.Close()

	if err := defaultChargerResetGuard.manualSoftReset(bus); err != nil {
		return err
	}
	if _, err := ensureCellCount(bus, expectedCells); err != nil {
		if expectedCells > 0 {
			return disableChargingFailSafe(bus, err)
		}
		return err
	}
	if _, err := ensureADCEnabled(bus); err != nil {
		return err
	}
	if err := verifyPostResetConfiguration(bus, expectedCells); err != nil {
		return err
	}
	// REG_RST restored IINDPM to the chip default; put the configured limit back.
	// A failure is logged by the guard and must not turn a good reset into an error.
	_, _ = defaultInputLimitGuard.apply(bus, inputLimitFor(expectedCells, inputLimitMA))
	return nil
}

// inputLimitFor returns the limit that may be written. Without a real battery
// profile (USB-C mode) the system has no buffer: capping the input there could
// brown the Pi out, so nothing is ever written.
func inputLimitFor(expectedCells, inputLimitMA int) int {
	if expectedCells == 0 {
		return 0
	}
	return inputLimitMA
}

func readMuPiHATTelemetry(expectedCells, inputLimitMA int) (mupihat.Telemetry, error) {
	inputLimitMA = inputLimitFor(expectedCells, inputLimitMA)
	chargerI2CMu.Lock()
	defer chargerI2CMu.Unlock()
	if _, err := os.Stat(i2cDevicePath); err != nil {
		return mupihat.Telemetry{}, fmt.Errorf("mupihat not reachable: %w", err)
	}
	bus, err := openI2CBus(i2cDevicePath, bq25792Address)
	if err != nil {
		return mupihat.Telemetry{}, err
	}
	defer bus.Close()

	telemetry, err := telemetryFromBus(bus, expectedCells, inputLimitMA, defaultChargerResetGuard, defaultInputLimitGuard)
	if errors.Is(err, unix.EREMOTEIO) || errors.Is(err, unix.EIO) {
		// The charger occasionally NACKs (seen on a MuPiHAT box about every
		// fourth read, as EREMOTEIO or EIO); every step is idempotent, so try
		// once more.
		time.Sleep(20 * time.Millisecond)
		telemetry, err = telemetryFromBus(bus, expectedCells, inputLimitMA, defaultChargerResetGuard, defaultInputLimitGuard)
	}
	return telemetry, err
}

// telemetryFromBus prepares the charger (CELL, ADC_EN, recovery), applies the
// configured input current limit and reads the telemetry registers. Split from
// readMuPiHATTelemetry so the whole sequence can run against a fake bus.
func telemetryFromBus(bus chargerBus, expectedCells, inputLimitMA int, resetGuard *chargerResetGuard, limitGuard *inputLimitGuard) (mupihat.Telemetry, error) {
	recovered, recoveryReason, err := prepareMuPiHATWithGuard(bus, expectedCells, resetGuard)
	if err != nil {
		return mupihat.Telemetry{}, err
	}
	if recovered {
		log.Printf("MuPiHAT: charger recovery completed (%s)", recoveryReason)
	}

	// Apply the configured input current limit before the registers are read so
	// the telemetry reports the value that is actually in force. A refused write
	// never fails the telemetry: battery monitoring has to keep working.
	// Only with a battery profile, like the input limit. The watchdog goes
	// first: everything below is lost again when it expires.
	if expectedCells > 0 {
		if _, err := ensureWatchdogDisabled(bus); err != nil {
			if err.Error() != watchdogErr {
				log.Printf("MuPiHAT: %v", err)
			}
			watchdogErr = err.Error()
		} else {
			watchdogErr = ""
		}
	}
	limitApplied, limitErr := limitGuard.apply(bus, inputLimitMA)
	if expectedCells > 0 {
		if _, err := ensureIBATSensing(bus); err != nil {
			if err.Error() != ibatSensingErr {
				log.Printf("MuPiHAT: %v", err)
			}
			ibatSensingErr = err.Error()
		} else {
			ibatSensingErr = ""
		}
	}

	var raw mupihat.RawRegisters
	var readErr error
	if raw.MinimalSystemVoltage, readErr = bus.read1(mupihat.RegMinimalSystemVoltage); readErr != nil {
		return mupihat.Telemetry{}, readErr
	}
	if raw.ChargeVoltageHi, raw.ChargeVoltageLo, readErr = bus.read2(mupihat.RegChargeVoltageLimit); readErr != nil {
		return mupihat.Telemetry{}, readErr
	}
	if raw.ChargeCurrentHi, raw.ChargeCurrentLo, readErr = bus.read2(mupihat.RegChargeCurrentLimit); readErr != nil {
		return mupihat.Telemetry{}, readErr
	}
	if raw.InputCurrentHi, raw.InputCurrentLo, readErr = bus.read2(mupihat.RegInputCurrentLimit); readErr != nil {
		return mupihat.Telemetry{}, readErr
	}
	if raw.RechargeControl, readErr = bus.read1(mupihat.RegRechargeControl); readErr != nil {
		return mupihat.Telemetry{}, readErr
	}
	if raw.ChargerControl1, readErr = bus.read1(mupihat.RegChargerControl1); readErr != nil {
		return mupihat.Telemetry{}, readErr
	}
	if raw.ChargerControl5, readErr = bus.read1(mupihat.RegChargerControl5); readErr != nil {
		return mupihat.Telemetry{}, readErr
	}
	if raw.ChargerStatus0, readErr = bus.read1(mupihat.RegChargerStatus0); readErr != nil {
		return mupihat.Telemetry{}, readErr
	}
	if raw.ChargerStatus1, readErr = bus.read1(mupihat.RegChargerStatus1); readErr != nil {
		return mupihat.Telemetry{}, readErr
	}
	if raw.ChargerStatus2, readErr = bus.read1(mupihat.RegChargerStatus2); readErr != nil {
		return mupihat.Telemetry{}, readErr
	}
	if raw.ADCControl, readErr = bus.read1(mupihat.RegADCControl); readErr != nil {
		return mupihat.Telemetry{}, readErr
	}
	if raw.IBUSHi, raw.IBUSLo, readErr = bus.read2(mupihat.RegIBUSADC); readErr != nil {
		return mupihat.Telemetry{}, readErr
	}
	if raw.IBATHi, raw.IBATLo, readErr = bus.read2(mupihat.RegIBATADC); readErr != nil {
		return mupihat.Telemetry{}, readErr
	}
	if raw.VBUSHi, raw.VBUSLo, readErr = bus.read2(mupihat.RegVBUSADC); readErr != nil {
		return mupihat.Telemetry{}, readErr
	}
	if raw.VBATHi, raw.VBATLo, readErr = bus.read2(mupihat.RegVBATADC); readErr != nil {
		return mupihat.Telemetry{}, readErr
	}
	if raw.TDIEHi, raw.TDIELo, readErr = bus.read2(mupihat.RegTDIEADC); readErr != nil {
		return mupihat.Telemetry{}, readErr
	}
	telemetry := mupihat.Decode(raw)
	telemetry.RecoveryPerformed = recovered
	telemetry.RecoveryReason = recoveryReason
	telemetry.InputCurrentTargetMA = inputLimitMA
	telemetry.InputCurrentLimitApplied = limitApplied
	if limitErr != nil {
		telemetry.InputCurrentLimitError = limitErr.Error()
	}
	if !telemetry.ADCEnabled {
		return mupihat.Telemetry{}, fmt.Errorf("ADC_EN read-back is clear after charger preparation")
	}
	if expectedCells > 0 && telemetry.CellCount != expectedCells {
		return mupihat.Telemetry{}, fmt.Errorf("CELL read-back is %dS, expected %dS", telemetry.CellCount, expectedCells)
	}
	return telemetry, nil
}
