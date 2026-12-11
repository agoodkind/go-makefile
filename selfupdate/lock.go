package selfupdate

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"syscall"
)

var errLockDescriptorOverflow = errors.New("exceeds int range")

// WithLock serializes update work across processes.
//
// It acquires a lock in the state file's directory before it runs the
// callback.
//
//	if err := WithLock(ctx, statePath, applyUpdate); err != nil {
//	    return fmt.Errorf("run installer with the update lock: %w", err)
//	}
//	// Effect: applyUpdate finishes before another process acquires the lock.
func WithLock(
	ctx context.Context,
	statePath string,
	action func() error,
) error {
	log := slog.Default()
	if err := ctx.Err(); err != nil {
		log.WarnContext(ctx, "update lock context canceled before acquire", "err", err)

		return fmt.Errorf("context canceled before update lock: %w", err)
	}

	if statePath == "" {
		return errStatePathRequired
	}

	lockPath := filepath.Join(filepath.Dir(statePath), "update.lock")
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o700); err != nil {
		log.WarnContext(ctx, "update lock create dir failed", "path", lockPath, "err", err)

		return fmt.Errorf("create update lock dir: %w", err)
	}

	file, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		log.WarnContext(ctx, "update lock open failed", "path", lockPath, "err", err)

		return fmt.Errorf("open update lock: %w", err)
	}

	defer func() { _ = file.Close() }()
	descriptor := file.Fd()
	if descriptor > uintptr(int(^uint32(0)>>1)) {
		return fmt.Errorf("update lock fd %d %w", descriptor, errLockDescriptorOverflow)
	}

	if err := syscall.Flock(int(descriptor), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		log.WarnContext(ctx, "update lock acquire failed", "path", lockPath, "err", err)

		return fmt.Errorf("update already running: %w", err)
	}

	defer func() { _ = syscall.Flock(int(descriptor), syscall.LOCK_UN) }()
	if err := ctx.Err(); err != nil {
		log.WarnContext(ctx, "update lock context canceled after acquire", "err", err)

		return fmt.Errorf("context canceled after update lock: %w", err)
	}

	return action()
}
