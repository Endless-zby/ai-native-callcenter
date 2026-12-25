//go:build linux

// SPDX-License-Identifier: Apache-2.0

package serverusage

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"syscall"
	"time"
)

const (
	procDir              = "/proc"
	diskMountPath        = "/"
	initialCPUSampleTime = 100 * time.Millisecond
)

type linuxCollector struct {
	mu          sync.Mutex
	previous    cpuTimes
	hasPrevious bool
}

func newSystemCollector() Collector { return &linuxCollector{} }

// Collect reads CPU, memory, load and root filesystem usage from procfs and
// statfs. The first call takes a short baseline so the first sample is useful.
func (c *linuxCollector) Collect(ctx context.Context) (Sample, error) {
	if err := ctx.Err(); err != nil {
		return Sample{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	current, err := readCPUStat(procDir + "/stat")
	if err != nil {
		return Sample{}, err
	}
	previous, hasPrevious := c.previous, c.hasPrevious
	if !hasPrevious {
		timer := time.NewTimer(initialCPUSampleTime)
		select {
		case <-ctx.Done():
			timer.Stop()
			return Sample{}, ctx.Err()
		case <-timer.C:
		}
		previous = current
		current, err = readCPUStat(procDir + "/stat")
		if err != nil {
			return Sample{}, err
		}
	}
	c.previous, c.hasPrevious = current, true

	memory, err := readMemoryUsage(procDir + "/meminfo")
	if err != nil {
		return Sample{}, err
	}
	loads, err := readLoadAvg(procDir + "/loadavg")
	if err != nil {
		return Sample{}, err
	}
	disk, err := readDiskUsage(diskMountPath)
	if err != nil {
		return Sample{}, err
	}

	return Sample{
		CPUUsagePct:      cpuUsagePct(previous, current),
		Load1:            loads[0],
		Load5:            loads[1],
		Load15:           loads[2],
		MemoryUsedBytes:  memory.usedBytes,
		MemoryTotalBytes: memory.totalBytes,
		MemoryUsagePct:   memory.usagePct,
		DiskUsedBytes:    disk.usedBytes,
		DiskTotalBytes:   disk.totalBytes,
		DiskUsagePct:     disk.usagePct,
	}, nil
}

func readCPUStat(path string) (cpuTimes, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return cpuTimes{}, fmt.Errorf("read cpu stat: %w", err)
	}
	return parseCPUStat(string(content))
}

func readMemoryUsage(path string) (memoryUsage, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return memoryUsage{}, fmt.Errorf("read memory info: %w", err)
	}
	return parseMemInfo(string(content))
}

func readLoadAvg(path string) ([3]float64, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return [3]float64{}, fmt.Errorf("read load average: %w", err)
	}
	return parseLoadAvg(string(content))
}

func readDiskUsage(path string) (diskUsage, error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(path, &stat); err != nil {
		return diskUsage{}, fmt.Errorf("statfs %s: %w", path, err)
	}
	if stat.Bsize <= 0 {
		return diskUsage{}, errors.New("filesystem block size is not positive")
	}
	blockSize := uint64(stat.Bsize)
	total := stat.Blocks * blockSize
	free := stat.Bfree * blockSize
	if total == 0 {
		return diskUsage{}, errors.New("filesystem total size is zero")
	}
	if free > total {
		free = total
	}
	return usageFromBytes(total-free, total)
}
