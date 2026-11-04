package postkeep

import (
	"context"
	"errors"
	"fmt"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/source"
)

// Errors returned by RegisterSource.
var (
	// ErrNilSource is returned by RegisterSource for a nil Source.
	ErrNilSource = errors.New("postkeep: nil source")

	// ErrDuplicateSource is returned by RegisterSource when a Source with the
	// same Name is already registered.
	ErrDuplicateSource = errors.New("postkeep: source name already registered")
)

// The Client is the Ingester every registered Source commits through.
var _ source.Ingester = (*Client)(nil)

// RegisterSource adds an input to the Client. Start runs each registered
// Source's Run in its own goroutine with the Client as its source.Ingester, so
// every Source's events go through Ingest and the same routing rules; there is
// no per-Source ingest path. Stop (or cancelling Start's context) cancels the
// context passed to Run and waits for Run to return.
//
// Sources must be registered before Start and need a non-empty, unique Name.
func (c *Client) RegisterSource(s source.Source) error {
	if s == nil {
		return ErrNilSource
	}
	name := s.Name()
	if name == "" {
		return errors.New("postkeep: source name is empty")
	}
	c.runMu.Lock()
	defer c.runMu.Unlock()
	if c.state != 0 {
		return ErrStarted
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, have := range c.sources {
		if have.Name() == name {
			return fmt.Errorf("%w: %q", ErrDuplicateSource, name)
		}
	}
	c.sources = append(c.sources, s)
	return nil
}

func (c *Client) registeredSources() []source.Source {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return append([]source.Source(nil), c.sources...)
}

// runSource runs one Source until ctx is done. A Run error is logged; it does
// not stop the Client or other Sources.
func (c *Client) runSource(ctx context.Context, s source.Source) {
	log := c.log.With().Str("source", s.Name()).Logger()
	if err := s.Run(ctx, c); err != nil && ctx.Err() == nil {
		log.Error().Ctx(ctx).Err(err).Msg("postkeep source stopped with error")
		return
	}
	log.Debug().Ctx(ctx).Msg("postkeep source stopped")
}
