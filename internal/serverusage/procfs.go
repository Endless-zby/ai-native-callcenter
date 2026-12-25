// SPDX-License-Identifier: Apache-2.0

package serverusage

import (
	"bufio"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

type cpuTimes struct {
	busy  uint64
	total uint64
}

type memoryUsage struct {
	usedBytes  int64
	totalBytes int64
	usagePct   float64
}

type diskUsage struct {
	usedBytes  int64
	totalBytes int64
	usagePct   float64
}

// parseCPUStat reads the aggregate "cpu" line from /proc/stat. Guest counters
// are already included in user/nice on Linux, so only the first eight counters
// contribute to the total. Idle and iowait are not busy time.
func parseCPUStat(content string) (cpuTimes, error) {
	scanner := bufio.NewScanner(strings.NewReader(content))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) == 0 || fields[0] != "cpu" {
			continue
		}
		if len(fields) < 5 {
			return cpuTimes{}, errors.New("cpu line has fewer than four counters")
		}
		counters := fields[1:]
		if len(counters) > 8 {
			counters = counters[:8]
		}
		var total, idle uint64
		for index, field := range counters {
			value, err := strconv.ParseUint(field, 10, 64)
			if err != nil {
				return cpuTimes{}, fmt.Errorf("parse cpu counter %d: %w", index, err)
			}
			total += value
			if index == 3 || index == 4 {
				idle += value
			}
		}
		if total == 0 {
			return cpuTimes{}, errors.New("cpu counters are all zero")
		}
		return cpuTimes{busy: total - idle, total: total}, nil
	}
	return cpuTimes{}, errors.New("no aggregate cpu line")
}

func cpuUsagePct(previous, current cpuTimes) float64 {
	if current.total <= previous.total || current.busy < previous.busy {
		return 0
	}
	deltaTotal := current.total - previous.total
	deltaBusy := current.busy - previous.busy
	return clampPct(float64(deltaBusy) / float64(deltaTotal) * 100)
}

// parseMemInfo reads total and available memory from /proc/meminfo. Used
// memory subtracts MemAvailable when the kernel provides it, otherwise
// MemFree + Buffers + Cached.
func parseMemInfo(content string) (memoryUsage, error) {
	values := make(map[string]uint64)
	scanner := bufio.NewScanner(strings.NewReader(content))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 2 || !strings.HasSuffix(fields[0], ":") {
			continue
		}
		value, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil {
			return memoryUsage{}, fmt.Errorf("parse meminfo %s: %w", fields[0], err)
		}
		values[strings.TrimSuffix(fields[0], ":")] = value
	}
	if err := scanner.Err(); err != nil {
		return memoryUsage{}, err
	}
	totalKib, ok := values["MemTotal"]
	if !ok || totalKib == 0 {
		return memoryUsage{}, errors.New("meminfo has no MemTotal")
	}
	availableKib, ok := values["MemAvailable"]
	if !ok {
		availableKib = values["MemFree"] + values["Buffers"] + values["Cached"]
	}
	if availableKib > totalKib {
		availableKib = totalKib
	}
	usedKib := totalKib - availableKib
	totalBytes := int64(totalKib) * 1024
	usedBytes := int64(usedKib) * 1024
	return memoryUsage{
		usedBytes:  usedBytes,
		totalBytes: totalBytes,
		usagePct:   clampPct(float64(usedKib) / float64(totalKib) * 100),
	}, nil
}

// parseLoadAvg reads the 1, 5 and 15 minute load averages from /proc/loadavg.
func parseLoadAvg(content string) ([3]float64, error) {
	fields := strings.Fields(strings.TrimSpace(content))
	if len(fields) < 3 {
		return [3]float64{}, errors.New("loadavg has fewer than three values")
	}
	var loads [3]float64
	for index := range loads {
		value, err := strconv.ParseFloat(fields[index], 64)
		if err != nil || value < 0 || math.IsNaN(value) || math.IsInf(value, 0) {
			return [3]float64{}, fmt.Errorf("parse load average %d: %q", index+1, fields[index])
		}
		loads[index] = round2(value)
	}
	return loads, nil
}

func usageFromBytes(used, total uint64) (diskUsage, error) {
	if total == 0 {
		return diskUsage{}, errors.New("total size is zero")
	}
	if used > total {
		used = total
	}
	usedBytes := int64(used)
	totalBytes := int64(total)
	return diskUsage{
		usedBytes:  usedBytes,
		totalBytes: totalBytes,
		usagePct:   clampPct(float64(used) / float64(total) * 100),
	}, nil
}
