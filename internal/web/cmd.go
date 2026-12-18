package web

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/internal/cli"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/servicectl"
)

const defaultListen = "127.0.0.1:0"

func init() { cli.Register(NewCommand) }

func NewCommand() *cobra.Command {
	var listen string
	var allowHosts []string
	var noOpen bool
	c := &cobra.Command{
		Use:  "web",
		Args: command.Args(0, 0),
		PreRunE: func(*cobra.Command, []string) error {
			if err := command.NoJSON(); err != nil {
				return err
			}
			if _, err := ParseListen(listen); err != nil {
				return err
			}
			_, err := parseAllowHosts(allowHosts)
			return err
		},
		RunE: func(c *cobra.Command, _ []string) error {
			return command.Exit(run(c.Context(), listen, allowHosts, noOpen))
		},
	}
	listen = defaultListen
	command.Checked(c.Flags(), &listen, "listen", "", func(value string) error {
		_, err := ParseListen(value)
		return err
	})
	c.Flags().StringArrayVar(&allowHosts, "allow-host", nil, "")
	c.Flags().BoolVar(&noOpen, "no-open", false, "")
	command.RequireProject(c)
	command.Streaming(c)
	return c
}

func parseAllowHosts(raw []string) ([]string, error) {
	names := make([]string, 0, len(raw))
	for _, value := range raw {
		name, err := ParseAllowHost(value)
		if err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	return names, nil
}

func run(parent context.Context, listen string, allowHosts []string, noOpen bool) int {
	if parent == nil {
		parent = context.Background()
	}
	ctx, stop := signal.NotifyContext(parent, os.Interrupt, syscall.SIGTERM)
	defer stop()
	config.BindEffectiveLanguage()
	cfg, err := config.Load(true)
	if err != nil {
		return command.Fail(err)
	}
	cwd, err := os.Getwd()
	if err != nil {
		return command.Fail(err)
	}
	openCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	session, err := remote.Open(servicectl.WithCancelParent(openCtx, ctx), cfg, cwd)
	cancel()
	if err != nil {
		return command.Fail(err)
	}
	address, err := ParseListen(listen)
	if err != nil {
		return command.Fail(err)
	}
	extra, err := parseAllowHosts(allowHosts)
	if err != nil {
		return command.Fail(err)
	}
	var names []string
	if name := listenName(address); name != "" {
		names = append(names, name)
	}
	names = append(names, extra...)
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return command.Fail(err)
	}
	opener := openBrowser
	if noOpen {
		opener = nil
	}
	return serve(ctx, listener, names, NewSessionBackend(session, cwd), defaultLanguage(), os.Stdout, os.Stderr, opener)
}

func serve(ctx context.Context, listener net.Listener, names []string, backend Backend, language string, out, errOut io.Writer, opener func(string, func(error)) error) int {
	defer listener.Close()
	bound, err := netip.ParseAddrPort(listener.Addr().String())
	if err != nil {
		return command.Fail(err)
	}
	bound = netip.AddrPortFrom(bound.Addr().Unmap(), bound.Port())
	assets, err := newAssetHandler()
	if err != nil {
		return command.Fail(err)
	}
	serveCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	handler, err := newGuardedHandler(serveCtx, bound, names, backend, language, assets)
	if err != nil {
		return command.Fail(err)
	}
	httpServer := &http.Server{
		Handler: handler.guard, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute,
		BaseContext: func(net.Listener) context.Context { return serveCtx },
	}
	httpServer.RegisterOnShutdown(cancel)
	query := url.Values{"token": {handler.guard.launchToken}}.Encode()
	var launchURLs []string
	for _, host := range launchHosts(bound, names) {
		launchURLs = append(launchURLs, (&url.URL{Scheme: "http", Host: host, Path: "/", RawQuery: query}).String())
	}
	launchURL := launchURLs[0]
	if len(launchURLs) == 1 {
		fmt.Fprintln(out, config.Text("web.srv_listening", launchURL))
	} else {
		fmt.Fprintln(out, config.Text("web.srv_listening_many", strings.Join(launchURLs, "\n")))
	}
	if !bound.Addr().IsLoopback() {
		fmt.Fprintln(errOut, config.Text("web.srv_exposed_warning", bound.String()))
		opener = nil
	}
	var errMu sync.Mutex
	warnOpen := func(openErr error) {
		if openErr == nil {
			return
		}
		errMu.Lock()
		defer errMu.Unlock()
		fmt.Fprintln(errOut, config.Text("web.srv_open_failed", openErr.Error()))
	}
	if opener != nil {
		if err := opener(launchURL, warnOpen); err != nil {
			warnOpen(err)
		}
	}
	failed := make(chan error, 1)
	go func() { failed <- httpServer.Serve(listener) }()
	select {
	case err := <-failed:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			return command.Fail(err)
		}
		return 0
	case <-ctx.Done():
	}
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer shutdownCancel()
	_ = httpServer.Shutdown(shutdownCtx)
	_ = httpServer.Close()
	return 0
}

var interfaceAddrs = net.InterfaceAddrs

func launchHosts(bound netip.AddrPort, names []string) []string {
	port := bound.Port()
	var hosts []string
	addr := bound.Addr()
	if addr.IsUnspecified() {
		var loopback []string
		if found, err := interfaceAddrs(); err == nil {
			for _, item := range found {
				network, ok := item.(*net.IPNet)
				if !ok {
					continue
				}
				ip, ok := netip.AddrFromSlice(network.IP)
				if !ok {
					continue
				}
				ip = ip.Unmap()
				if ip.Is6() && addr.Is4() || ip.Is6() && ip.IsLinkLocalUnicast() || ip.IsMulticast() || ip.IsUnspecified() {
					continue
				}
				host := netip.AddrPortFrom(ip, port).String()
				if ip.IsLoopback() {
					loopback = append(loopback, host)
				} else {
					hosts = append(hosts, host)
				}
			}
		}
		hosts = append(hosts, loopback...)
		if len(hosts) == 0 {
			hosts = append(hosts, netip.AddrPortFrom(netip.MustParseAddr("127.0.0.1"), port).String())
		}
	} else {
		hosts = append(hosts, bound.String())
	}
	portText := strconv.Itoa(int(port))
	for _, name := range names {
		host := net.JoinHostPort(name, portText)
		if !slices.Contains(hosts, host) {
			hosts = append(hosts, host)
		}
	}
	return hosts
}

type guardedHandler struct {
	server *server
	guard  *guard
}

func newGuardedHandler(ctx context.Context, bound netip.AddrPort, names []string, backend Backend, language string, assets http.Handler) (guardedHandler, error) {
	g, err := newGuard(bound, names, nil)
	if err != nil {
		return guardedHandler{}, err
	}
	s := newServer(ctx, backend, g.csrfToken, language, assets)
	g.next = s.handler()
	return guardedHandler{server: s, guard: g}, nil
}

var browserCommand = defaultBrowserCommand

func defaultBrowserCommand(target string) (*exec.Cmd, error) {
	var name string
	var args []string
	switch runtime.GOOS {
	case "darwin":
		name, args = "open", []string{target}
	case "windows":
		name, args = "rundll32", []string{"url.dll,FileProtocolHandler", target}
	default:
		name, args = "xdg-open", []string{target}
	}
	path, err := exec.LookPath(name)
	if err != nil {
		return nil, err
	}
	return exec.Command(path, args...), nil
}

func openBrowser(target string, onExit func(error)) error {
	cmd, err := browserCommand(target)
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() {
		if err := cmd.Wait(); err != nil && onExit != nil {
			onExit(err)
		}
	}()
	return nil
}
