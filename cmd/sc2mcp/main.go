// Command sc2mcp is an MCP server exposing StarCraft II replay data over stdio.
package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/clafoutis/scii-mcp/internal/adapter/fs"
	mcpadapter "github.com/clafoutis/scii-mcp/internal/adapter/mcp"
	"github.com/clafoutis/scii-mcp/internal/adapter/s2prot"
	"github.com/clafoutis/scii-mcp/internal/adapter/sqlite"
	"github.com/clafoutis/scii-mcp/internal/config"
	"github.com/clafoutis/scii-mcp/internal/usecase"
)

const version = "0.1.0"

func main() {
	// stdout is the MCP channel: log to stderr only.
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	slog.SetDefault(log)
	if err := run(log); err != nil {
		log.Error("sc2mcp failed", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	cfg, err := config.Load(os.Args[1:], os.Getenv)
	if err != nil {
		return err
	}
	if len(cfg.PlayerNames) == 0 {
		log.Warn("no player names configured (SC2MCP_PLAYER_NAMES / -player-names): `me` will not resolve")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return serve(ctx, cfg, &sdk.StdioTransport{}, log)
}

// serve wires the server and runs it on t until the client disconnects or ctx
// is cancelled. On return the background index run has stopped and the index
// is closed, in that order.
func serve(ctx context.Context, cfg config.Config, t sdk.Transport, log *slog.Logger) error {
	idx, err := sqlite.Open(cfg.DBPath)
	if err != nil {
		return err
	}
	defer idx.Close() // runs last: after the indexer goroutine has stopped

	src := fs.NewSource(cfg.ReplayDirs, cfg.ReferenceDirs, fs.WithLogger(log))
	parser := s2prot.NewParser()
	cache := usecase.NewLRU(8)
	games := usecase.NewGameService(parser, idx, src, cache, cfg.PlayerNames)
	indexer := usecase.NewIndexer(src, parser, idx, cfg.PlayerNames)
	history := usecase.NewHistoryService(idx, indexer)

	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		st, err := indexer.Run(runCtx, "")
		switch {
		case runCtx.Err() != nil || errors.Is(err, context.Canceled):
			log.Info("startup index run cancelled")
		case err != nil:
			log.Error("startup index run failed", "err", err)
		default:
			log.Info("startup index run finished", "new", st.New, "updated", st.Updated,
				"removed", st.Removed, "failed", st.Failed, "games", st.Counts.All)
		}
	}()
	defer func() {
		cancel()
		<-done
	}()

	server := mcpadapter.NewServer(games, history, indexer, version)
	if err := server.Run(ctx, t); err != nil && ctx.Err() == nil {
		return err
	}
	return nil
}
