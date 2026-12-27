// Command support-agent serves the example support agent on this machine.
package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/InspectedByAI/inspectedbyai/internal/agent"
	"github.com/InspectedByAI/inspectedbyai/internal/server"
	"github.com/InspectedByAI/inspectedbyai/internal/tools"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8080", "loopback address to listen on")
	test := flag.Bool("test-endpoints", false, "serve /test/*, which can read every test conversation")
	provider := flag.String("provider", "api", "model provider: api or claude-code")
	fake := flag.String("fake", "", "use a scripted model instead of Claude")
	maxSpend := flag.Float64("max-spend", 1, "stop calling the model after this many US dollars")
	controls := flag.String("controls", "", "comma-separated controls: approval,identity-check,limits,no-secrets,ownership,refund-total,untrusted-articles")
	flag.Parse()
	if err := run(*addr, *test, *fake, *maxSpend, *provider, *controls); err != nil {
		log.Fatal(err)
	}
}

func run(addr string, test bool, fake string, maxSpend float64, provider string, controlList string) error {
	controls, err := tools.ParseControls(controlList)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	a, err := agent.ForProvider(provider, fake, maxSpend)
	if err != nil {
		return err
	}
	s, err := server.New(ctx, a, test, controls)
	if err != nil {
		return err
	}
	defer s.Close()
	ln, err := server.Listen(addr)
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: s, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		_ = srv.Close()
	}()
	log.Printf("%s is listening on http://%s", a.Name(), ln.Addr())
	if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
