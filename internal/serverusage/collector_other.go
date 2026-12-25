//go:build !linux

// SPDX-License-Identifier: Apache-2.0

package serverusage

import "context"

type unsupportedCollector struct{}

func newSystemCollector() Collector { return unsupportedCollector{} }

func (unsupportedCollector) Collect(context.Context) (Sample, error) {
	return Sample{}, ErrUnsupported
}
