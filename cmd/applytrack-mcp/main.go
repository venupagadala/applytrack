// Command applytrack-mcp is an MCP server (stdio) that lets AI agents such as
// Claude log and update job applications in applytrack.
//
// Configure with APPLYTRACK_URL and APPLYTRACK_API_KEY.
package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/venupagadala/applytrack/internal/client"
	"github.com/venupagadala/applytrack/internal/mcpserver"
)

const version = "0.1.0"

func main() {
	// stdout carries the MCP protocol; logs must go to stderr.
	log.SetOutput(os.Stderr)
	log.SetPrefix("applytrack-mcp: ")

	baseURL, apiKey := os.Getenv("APPLYTRACK_URL"), os.Getenv("APPLYTRACK_API_KEY")
	if baseURL == "" || apiKey == "" {
		log.Fatal("APPLYTRACK_URL and APPLYTRACK_API_KEY must be set")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	srv := mcpserver.New(client.New(baseURL, apiKey), version)
	if err := srv.Run(ctx, &mcp.StdioTransport{}); err != nil && ctx.Err() == nil {
		log.Fatal(err)
	}
}
