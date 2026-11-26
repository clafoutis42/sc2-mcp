// Package mcp exposes the use cases as MCP tools. Tool names, input schemas,
// descriptions and output shapes are the product: an agent reads only the
// descriptions, and every response lands in its context window.
package mcp

import (
	"context"
	"fmt"
	"log/slog"
	"reflect"
	"runtime/debug"

	"github.com/google/jsonschema-go/jsonschema"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/clafoutis/scii-mcp/internal/usecase"
)

const instructions = `StarCraft II replay analysis for coaching. Times are in-game clock time ("Faster" speed), ` +
	`given as {"s": seconds, "clock": "m:ss"}; time arguments take "m:ss" or seconds. ` +
	`Players are {id, name, race, is_me}; the player argument takes "me", the player id, or a name. ` +
	`Start with find_games (game summaries and ids) or get_game_overview, then drill into one game. ` +
	`Outputs are facts derived from tracker events; approximations are flagged in tool descriptions.`

type tools struct {
	g  *usecase.GameService
	h  *usecase.HistoryService
	ix *usecase.Indexer
}

// NewServer builds the MCP server with every tool registered.
func NewServer(g *usecase.GameService, h *usecase.HistoryService, ix *usecase.Indexer, version string) *sdk.Server {
	s := sdk.NewServer(&sdk.Implementation{Name: "sc2mcp", Version: version}, &sdk.ServerOptions{Instructions: instructions})
	t := &tools{g: g, h: h, ix: ix}
	t.addGameTools(s)
	t.addHistoryTools(s)
	return s
}

var schemaOpts = &jsonschema.ForOptions{TypeSchemas: map[reflect.Type]*jsonschema.Schema{
	reflect.TypeFor[TimeArg](): {Types: []string{"string", "number"}},
}}

// addTool registers a typed tool whose handler errors become IsError
// results (ErrArcade naming the tool) and whose panics are recovered.
func addTool[In, Out any](s *sdk.Server, name, desc string, h func(context.Context, In) (Out, error)) {
	schema, err := jsonschema.For[In](schemaOpts)
	if err != nil {
		panic(fmt.Sprintf("tool %s: input schema: %v", name, err)) // static programming error, caught by tests
	}
	sdk.AddTool(s, &sdk.Tool{Name: name, Description: desc, InputSchema: schema},
		func(ctx context.Context, _ *sdk.CallToolRequest, in In) (_ *sdk.CallToolResult, out Out, err error) {
			defer func() {
				if r := recover(); r != nil {
					slog.Error("tool panic", "tool", name, "panic", r, "stack", string(debug.Stack()))
					err = fmt.Errorf("internal error in %s: %v", name, r)
				}
			}()
			out, err = h(ctx, in)
			if err != nil {
				return nil, out, toolError(name, err)
			}
			return nil, out, nil
		})
}
