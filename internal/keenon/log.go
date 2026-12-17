// SPDX-License-Identifier: Apache-2.0

package keenon

import (
	"context"
	"errors"
	"log/slog"
	"net"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
)

const LogPrefix = "送物机器人 "

type logContextKey struct{}

type logContext struct {
	hotelID uuid.UUID
	callID  uuid.UUID
}

// WithLogContext correlates upstream requests with a hotel and, when present, a call.
func WithLogContext(ctx context.Context, hotelID, callID uuid.UUID) context.Context {
	return context.WithValue(ctx, logContextKey{}, logContext{hotelID: hotelID, callID: callID})
}

func (c *Client) apiLogger(ctx context.Context, method, path string) *slog.Logger {
	log := c.log.With("method", method, "path", path)
	ids, ok := ctx.Value(logContextKey{}).(logContext)
	if ok {
		log = log.With("hotelId", ids.hotelID)
		if ids.callID != uuid.Nil {
			log = log.With("callId", ids.callID)
		}
	}
	return log
}

// ErrorAttrs uses stable error metadata. Provider and database error messages
// may contain request bodies or the value of a rejected configuration field.
func ErrorAttrs(err error) slog.Attr {
	var pgErr *pgconn.PgError
	var netErr net.Error
	switch {
	case errors.As(err, &pgErr):
		return slog.Group("error", slog.String("kind", "database"), slog.String("sqlState", pgErr.Code))
	case errors.Is(err, context.Canceled):
		return slog.Group("error", slog.String("kind", "canceled"))
	case errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout()):
		return slog.Group("error", slog.String("kind", "timeout"))
	case errors.As(err, &netErr):
		return slog.Group("error", slog.String("kind", "network"))
	default:
		return slog.Group("error", slog.String("kind", "operation_failed"))
	}
}
