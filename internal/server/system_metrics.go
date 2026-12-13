package server

import (
	"math"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

type systemMetrics struct {
	CollectedAt    time.Time `json:"collected_at"`
	CPUPercent     float64   `json:"cpu_percent"`
	CPUCores       int       `json:"cpu_cores"`
	CPUFreqMHz     float64   `json:"cpu_freq_mhz"`
	RAMUsedBytes   uint64    `json:"ram_used_bytes"`
	RAMTotalBytes  uint64    `json:"ram_total_bytes"`
	RAMPercent     float64   `json:"ram_percent"`
	SwapUsedBytes  uint64    `json:"swap_used_bytes"`
	SwapTotalBytes uint64    `json:"swap_total_bytes"`
	DiskUsedBytes  uint64    `json:"disk_used_bytes"`
	DiskTotalBytes uint64    `json:"disk_total_bytes"`
	DiskPercent    float64   `json:"disk_percent"`
	TemperatureC   float64   `json:"temperature_c"`
	Load1          float64   `json:"load_1"`
	Load5          float64   `json:"load_5"`
	Load15         float64   `json:"load_15"`
	UptimeSeconds  float64   `json:"uptime_seconds"`
}

var (
	cpuMetricsMu    sync.Mutex
	cpuMetricsTotal uint64
	cpuMetricsIdle  uint64
	cpuMetricsValid bool
)

func roundedMetric(value float64) float64 {
	return math.Round(value*10) / 10
}

func parseProcStatCPU(raw string) (uint64, uint64, bool) {
	for _, line := range strings.Split(raw, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 5 || fields[0] != "cpu" {
			continue
		}
		values := make([]uint64, 0, len(fields)-1)
		for _, field := range fields[1:] {
			value, err := strconv.ParseUint(field, 10, 64)
			if err != nil {
				return 0, 0, false
			}
			values = append(values, value)
		}
		// Linux guest/guest_nice are already included in user/nice. Summing
		// only through steal avoids counting guest CPU time twice.
		limit := len(values)
		if limit > 8 {
			limit = 8
		}
		var total uint64
		for _, value := range values[:limit] {
			total += value
		}
		idle := values[3]
		if len(values) > 4 {
			idle += values[4]
		}
		return total, idle, total > 0
	}
	return 0, 0, false
}

func readCPUCounters() (uint64, uint64, bool) {
	raw, err := os.ReadFile("/proc/stat")
	if err != nil {
		return 0, 0, false
	}
	return parseProcStatCPU(string(raw))
}

func currentCPUPercent() float64 {
	cpuMetricsMu.Lock()
	defer cpuMetricsMu.Unlock()

	total, idle, ok := readCPUCounters()
	if !ok {
		return 0
	}
	if !cpuMetricsValid {
		time.Sleep(120 * time.Millisecond)
		total2, idle2, ok2 := readCPUCounters()
		if !ok2 {
			return 0
		}
		cpuMetricsTotal, cpuMetricsIdle, cpuMetricsValid = total2, idle2, true
		if total2 <= total {
			return 0
		}
		totalDelta := total2 - total
		idleDelta := idle2 - idle
		return roundedMetric(100 * (1 - float64(idleDelta)/float64(totalDelta)))
	}
	if total <= cpuMetricsTotal {
		cpuMetricsTotal, cpuMetricsIdle = total, idle
		return 0
	}
	totalDelta := total - cpuMetricsTotal
	idleDelta := uint64(0)
	if idle >= cpuMetricsIdle {
		idleDelta = idle - cpuMetricsIdle
	}
	cpuMetricsTotal, cpuMetricsIdle = total, idle
	return roundedMetric(100 * (1 - float64(idleDelta)/float64(totalDelta)))
}

func parseMemInfo(raw string) map[string]uint64 {
	result := map[string]uint64{}
	for _, line := range strings.Split(raw, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		key := strings.TrimSuffix(fields[0], ":")
		value, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil {
			continue
		}
		if len(fields) >= 3 && strings.EqualFold(fields[2], "kB") {
			value *= 1024
		}
		result[key] = value
	}
	return result
}

func metricPercent(used, total uint64) float64 {
	if total == 0 {
		return 0
	}
	return roundedMetric(float64(used) * 100 / float64(total))
}

func readFloatFile(path string, divisor float64) float64 {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	value, err := strconv.ParseFloat(strings.TrimSpace(string(raw)), 64)
	if err != nil {
		return 0
	}
	if divisor > 0 {
		value /= divisor
	}
	return roundedMetric(value)
}

func collectSystemMetrics() systemMetrics {
	result := systemMetrics{
		CollectedAt:  time.Now().UTC(),
		CPUPercent:   currentCPUPercent(),
		CPUCores:     runtime.NumCPU(),
		CPUFreqMHz:   readFloatFile("/sys/devices/system/cpu/cpu0/cpufreq/scaling_cur_freq", 1000),
		TemperatureC: readFloatFile("/sys/class/thermal/thermal_zone0/temp", 1000),
	}

	if raw, err := os.ReadFile("/proc/meminfo"); err == nil {
		mem := parseMemInfo(string(raw))
		result.RAMTotalBytes = mem["MemTotal"]
		available := mem["MemAvailable"]
		if available <= result.RAMTotalBytes {
			result.RAMUsedBytes = result.RAMTotalBytes - available
		}
		result.RAMPercent = metricPercent(result.RAMUsedBytes, result.RAMTotalBytes)
		result.SwapTotalBytes = mem["SwapTotal"]
		if mem["SwapFree"] <= result.SwapTotalBytes {
			result.SwapUsedBytes = result.SwapTotalBytes - mem["SwapFree"]
		}
	}

	var stat syscall.Statfs_t
	if err := syscall.Statfs("/", &stat); err == nil {
		blockSize := uint64(stat.Bsize)
		result.DiskTotalBytes = stat.Blocks * blockSize
		free := stat.Bfree * blockSize
		if free <= result.DiskTotalBytes {
			result.DiskUsedBytes = result.DiskTotalBytes - free
		}
		result.DiskPercent = metricPercent(result.DiskUsedBytes, result.DiskTotalBytes)
	}

	if raw, err := os.ReadFile("/proc/loadavg"); err == nil {
		fields := strings.Fields(string(raw))
		if len(fields) >= 3 {
			result.Load1, _ = strconv.ParseFloat(fields[0], 64)
			result.Load5, _ = strconv.ParseFloat(fields[1], 64)
			result.Load15, _ = strconv.ParseFloat(fields[2], 64)
			result.Load1 = roundedMetric(result.Load1)
			result.Load5 = roundedMetric(result.Load5)
			result.Load15 = roundedMetric(result.Load15)
		}
	}

	// /proc/uptime contains a second field; readFloatFile only accepts a
	// single number, so parse the first field here when available.
	if raw, err := os.ReadFile("/proc/uptime"); err == nil {
		if fields := strings.Fields(string(raw)); len(fields) > 0 {
			result.UptimeSeconds, _ = strconv.ParseFloat(fields[0], 64)
			result.UptimeSeconds = roundedMetric(result.UptimeSeconds)
		}
	}
	return result
}
