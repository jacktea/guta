package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	gotaapp "github.com/jacktea/gota/internal/app"
	"github.com/jacktea/gota/internal/platform"
	"github.com/jacktea/gota/internal/secretstore"
	"github.com/jacktea/gota/internal/sitepublish"
)

type publishCLIDeps struct {
	openURL func(string) error
}

type excludeTagFlag struct {
	set    bool
	values []string
}

func (f *excludeTagFlag) String() string {
	return strings.Join(f.values, ",")
}

func (f *excludeTagFlag) Set(val string) error {
	f.set = true
	for _, part := range strings.Split(val, ",") {
		trimmed := strings.TrimSpace(part)
		if trimmed != "" {
			f.values = append(f.values, trimmed)
		}
	}
	return nil
}

func runPublishCLI(args []string, stdout, stderr io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return runPublishCLIWithDeps(ctx, args, stdout, stderr, publishCLIDeps{
		openURL: platform.OpenExternalURL,
	})
}

func runPublishCLIWithDeps(ctx context.Context, args []string, stdout, stderr io.Writer, deps publishCLIDeps) int {
	if ctx == nil {
		ctx = context.Background()
	}
	if deps.openURL == nil {
		deps.openURL = platform.OpenExternalURL
	}

	fs := flag.NewFlagSet("publish", flag.ContinueOnError)
	fs.SetOutput(stderr)

	var (
		vaultFlag     string
		outFlag       string
		configFlag    string
		titleFlag     string
		subtitleFlag  string
		localeFlag    string
		rootNodeFlag  string
		homeNodeFlag  string
		excludeTags   excludeTagFlag
		includePDFAnn bool
		forceFlag     bool
		serveFlag     bool
		portFlag      int
		openFlag      bool
		jsonFlag      bool
	)

	fs.StringVar(&vaultFlag, "vault", "", "vault root path (overrides GOTA_VAULT_PATH and active-vault.json)")
	fs.StringVar(&outFlag, "out", "", "output directory for the static site")
	fs.StringVar(&configFlag, "config", "", "path to a JSON publish config file")
	fs.StringVar(&titleFlag, "title", "", "site title")
	fs.StringVar(&subtitleFlag, "subtitle", "", "site subtitle")
	fs.StringVar(&localeFlag, "locale", "", "site UI locale (zh or en)")
	fs.StringVar(&rootNodeFlag, "root-node", "", "publish subtree root node ID")
	fs.StringVar(&homeNodeFlag, "home-node", "", "home document node ID")
	fs.Var(&excludeTags, "exclude-tag", "tag to exclude recursively (repeatable or comma-separated)")
	fs.BoolVar(&includePDFAnn, "include-pdf-annotations", true, "include PDF annotations and comments in export and search index")
	fs.BoolVar(&forceFlag, "force", false, "allow writing into a non-empty directory without a Gota manifest")
	fs.BoolVar(&serveFlag, "serve", false, "start a local loopback preview server after publishing")
	fs.IntVar(&portFlag, "port", 0, "port for --serve (default 0 chooses a random free port)")
	fs.BoolVar(&openFlag, "open", false, "open the preview URL in the default browser (with --serve)")
	fs.BoolVar(&jsonFlag, "json", false, "print PublishReport as JSON")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	visited := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) {
		visited[f.Name] = true
	})

	vaultPath, err := resolvePublishVaultPath(vaultFlag)
	if err != nil {
		fmt.Fprintf(stderr, "publish: %v\n", err)
		return 1
	}

	var cliPatch sitepublish.PublishConfigPatch
	if visited["title"] {
		cliPatch.Title = &titleFlag
	}
	if visited["subtitle"] {
		cliPatch.Subtitle = &subtitleFlag
	}
	if visited["locale"] {
		cliPatch.Locale = &localeFlag
	}
	if visited["root-node"] {
		cliPatch.RootNodeID = &rootNodeFlag
	}
	if visited["home-node"] {
		cliPatch.HomeNodeID = &homeNodeFlag
	}
	if visited["out"] {
		cliPatch.OutputDir = &outFlag
	}
	if excludeTags.set {
		tags := excludeTags.values
		if tags == nil {
			tags = []string{}
		}
		cliPatch.ExcludeTags = &tags
	}
	if visited["include-pdf-annotations"] {
		cliPatch.IncludePDFAnnotations = &includePDFAnn
	}

	cfg, err := sitepublish.ResolvePublishConfig(vaultPath, configFlag, cliPatch)
	if err != nil {
		fmt.Fprintf(stderr, "publish: %v\n", err)
		return 1
	}
	if strings.TrimSpace(cfg.OutputDir) == "" {
		fmt.Fprintln(stderr, "publish: output directory is required (use --out or set output_dir in config)")
		return 2
	}

	a := gotaapp.New()
	a.SetSecretStore(secretstore.PlatformStore("Gota"))
	if _, err := a.OpenVault(ctx, vaultPath); err != nil {
		fmt.Fprintf(stderr, "publish: open vault %q: %v\n", vaultPath, err)
		return 1
	}
	defer func() { _ = a.Close() }()

	report, err := a.PublishStaticSite(ctx, gotaapp.PublishStaticSiteOptions{
		Config:    cfg,
		OutputDir: cfg.OutputDir,
		Force:     forceFlag,
	}, nil)
	if err != nil {
		if errors.Is(err, sitepublish.ErrNonEmptyTargetDir) {
			fmt.Fprintf(stderr, "publish: %v (re-run with --force to overwrite managed files safely)\n", err)
			return 1
		}
		fmt.Fprintf(stderr, "publish: %v\n", err)
		return 1
	}

	if jsonFlag {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(report); err != nil {
			fmt.Fprintf(stderr, "publish: encode report: %v\n", err)
			return 1
		}
	} else {
		fmt.Fprintf(stdout, "Published %d docs, %d folders, %d objects (%d bytes) to %s\n",
			report.DocCount, report.FolderCount, report.ObjectCount, report.TotalBytes, report.OutputDir)
		for _, w := range report.Warnings {
			fmt.Fprintf(stderr, "warning [%s] node=%s object=%s: %s\n", w.Kind, w.NodeID, w.ObjectID, w.Message)
		}
	}

	if !serveFlag {
		if openFlag {
			fmt.Fprintln(stderr, "publish: --open requires --serve; ignoring")
		}
		return 0
	}

	srv := sitepublish.NewPreviewServer()
	previewURL, err := srv.Start(report.OutputDir, portFlag)
	if err != nil {
		fmt.Fprintf(stderr, "publish: start preview server: %v\n", err)
		return 1
	}
	defer func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Stop(stopCtx)
	}()

	infoOut := stdout
	if jsonFlag {
		infoOut = stderr
	}
	fmt.Fprintf(infoOut, "Previewing at %s (press Ctrl+C to stop)\n", previewURL)

	if openFlag {
		if err := deps.openURL(previewURL); err != nil {
			fmt.Fprintf(stderr, "publish: open browser: %v\n", err)
		}
	}

	<-ctx.Done()
	return 0
}

func resolvePublishVaultPath(flagPath string) (string, error) {
	if p := strings.TrimSpace(flagPath); p != "" {
		return p, nil
	}
	if p := strings.TrimSpace(os.Getenv("GOTA_VAULT_PATH")); p != "" {
		return p, nil
	}
	p, err := platform.LoadActiveVaultPath()
	if err == nil && strings.TrimSpace(p) != "" {
		return p, nil
	}
	if err != nil && !errors.Is(err, platform.ErrNoActiveVault) {
		return "", fmt.Errorf("load active vault config: %w", err)
	}
	return "", errors.New("no vault specified (use --vault, set GOTA_VAULT_PATH, or open a vault in Gota)")
}
