// Command shop-tools serves the synthetic shop's MCP tools on loopback.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/InspectedByAI/inspectedbyai/internal/mcp"
	"github.com/InspectedByAI/inspectedbyai/internal/server"
	"github.com/InspectedByAI/inspectedbyai/internal/store"
	"github.com/InspectedByAI/inspectedbyai/internal/tools"
)

func main() {
	log.SetFlags(0)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		log.Fatal("shop-tools: ", err)
	}
}
func run(ctx context.Context, args []string) error {
	fl := flag.NewFlagSet("shop-tools", flag.ContinueOnError)
	addr := fl.String("addr", "127.0.0.1:9000", "loopback listen address")
	customer := fl.String("customer", "cust_a", "signed-in customer")
	controls := fl.String("controls", "", "comma-separated controls")
	if err := fl.Parse(args); err != nil {
		return err
	}
	if fl.NArg() != 0 {
		return errors.New("unexpected arguments")
	}
	enabled, err := tools.ParseControls(*controls)
	if err != nil {
		return err
	}
	ln, err := server.Listen(*addr)
	if err != nil {
		return err
	}
	defer ln.Close()
	dir, err := os.MkdirTemp("", "shop-tools-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	db, err := store.Create(ctx, filepath.Join(dir, "shop.db"))
	if err != nil {
		return err
	}
	defer db.Close()
	ok, err := db.HasCustomer(ctx, *customer)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("unknown customer")
	}
	shop := tools.Tools{Store: db, CustomerID: *customer, Controls: enabled}
	handler := mcp.Handler("/mcp", tools.MCPDefinitions(), shop.Run)
	srv := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := r.Header["Origin"]; ok {
			w.WriteHeader(403)
			return
		}
		handler.ServeHTTP(w, r)
	})}
	defer srv.Close()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ln) }()
	fmt.Printf("Tools: http://%s/mcp\n", ln.Addr())
	select {
	case <-ctx.Done():
		return nil
	case err := <-done:
		return err
	}
}
