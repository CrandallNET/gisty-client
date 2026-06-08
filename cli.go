package main

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"image"
	_ "image/png"
	"io"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Zebbeni/ansipx"
	"github.com/charmbracelet/lipgloss"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

const (
	// defaultBaseURL points at the production service documented by the upstream
	// API and acts as the default target unless the caller overrides it.
	defaultBaseURL = "https://gisty.link"

	// helpImageWidth is the exact width budget for the ANSI-rendered happy.png
	// block when the terminal is wide enough to show it.
	helpImageWidth = 40

	// defaultHelpWidth is used when stdout is not a real terminal and no runtime
	// width can be detected, such as in tests or redirected output.
	defaultHelpWidth = 80

	// minimumTextWidth prevents the text column from collapsing to something
	// unreadable when the terminal is only slightly wider than the image block.
	minimumTextWidth = 20
)

// happyPNGBytes embeds the local happy.png asset directly into the binary so the
// rendered help output works no matter where the compiled CLI is executed from.
//
//go:embed happy.png
var happyPNGBytes []byte

// detectTerminalWidth is overridable in tests so the responsive help layout can
// be exercised deterministically without a real TTY.
var detectTerminalWidth = func(w io.Writer) (int, bool) {
	file, ok := w.(*os.File)
	if !ok {
		return 0, false
	}

	width, _, err := term.GetSize(int(file.Fd()))
	if err != nil || width <= 0 {
		return 0, false
	}

	return width, true
}

// run builds the Cobra command tree and executes it with injected I/O so tests
// can assert exact behavior without spawning the compiled binary.
func run(ctx context.Context, args []string, stdout io.Writer, stderr io.Writer) error {
	cfg, err := loadRuntimeConfig()
	if err != nil {
		return err
	}

	root := newRootCommand(ctx, cfg)
	root.SetArgs(args)
	root.SetOut(stdout)
	root.SetErr(stderr)
	return root.Execute()
}

// newRootCommand defines the top-level CLI shape. Cobra provides the requested
// subcommand model while still letting the application keep its business logic
// in plain Go functions.
func newRootCommand(ctx context.Context, cfg *runtimeConfig) *cobra.Command {
	root := &cobra.Command{
		Use:   "gisty",
		Short: "CLI client for " + cfg.baseURL,
		Long: strings.TrimSpace(fmt.Sprintf(`
		
gisty is a CLI client for %s.

It uploads text content with "gisty put" and retrieves raw content with
"gisty get". Input can come from a file or stdin, and retrieval accepts either
a bare object hash or a full Gisty URL.
`, cfg.baseURL)),
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return writeRootHelp(cmd, cfg)
		},
		CompletionOptions: cobra.CompletionOptions{
			DisableDefaultCmd: true,
		},
	}

	root.SetHelpFunc(func(cmd *cobra.Command, args []string) {
		if err := writeCommandHelp(cmd, cfg); err != nil {
			_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "render help: %v\n", err)
		}
	})

	root.SetHelpCommand(newHelpCommand(root, cfg))
	root.AddCommand(newGetCommand(ctx, cfg))
	root.AddCommand(newPutCommand(ctx, cfg))

	return root
}

// newHelpCommand replaces Cobra's default generated help command so `gisty help`
// uses the same renderer as direct `--help` calls and the bare root command.
func newHelpCommand(root *cobra.Command, cfg *runtimeConfig) *cobra.Command {
	return &cobra.Command{
		Use:   "help [command]",
		Short: "Help about any command",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			target := root
			if len(args) == 1 {
				var err error
				target, _, err = root.Find(args)
				if err != nil {
					return err
				}
			}

			return writeCommandHelp(target, cfg)
		},
	}
}

// newGetCommand resolves an object identifier, fetches the raw content, and
// writes that content directly to stdout so it composes cleanly with pipelines.
func newGetCommand(ctx context.Context, cfg *runtimeConfig) *cobra.Command {
	var (
		baseURL  = cfg.baseURL
		filePath string
		timeout  time.Duration
	)

	cmd := &cobra.Command{
		Use:   "get <hash-or-url>",
		Short: "Download raw content from Gisty",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := newClient(baseURL, timeout)
			if err != nil {
				return err
			}

			body, err := client.Get(ctx, args[0])
			if err != nil {
				return err
			}

			return writeGetOutput(cmd.OutOrStdout(), body, filePath)
		},
	}

	// When a caller provides --file, the raw object bytes are written to disk
	// instead of stdout so shell pipelines and explicit file downloads are both
	// available without adding a separate subcommand.
	cmd.Flags().StringVarP(&filePath, "file", "f", "", "write downloaded content to file")
	cmd.Flags().StringVarP(&baseURL, "url", "u", cfg.baseURL, "base service URL")
	cmd.Flags().DurationVarP(&timeout, "timeout", "t", 30*time.Second, "HTTP timeout")

	return cmd
}

// newPutCommand reads input from a file or stdin, uploads it using the live API
// form contract, and prints the returned browser URL.
func newPutCommand(ctx context.Context, cfg *runtimeConfig) *cobra.Command {
	var (
		baseURL         = cfg.baseURL
		filePath        string
		timeout         time.Duration
		deleteAfterRead bool
	)

	cmd := &cobra.Command{
		Use:   "put [file|-]",
		Short: "Upload content to Gisty",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			input, err := readPutInput(args, filePath)
			if err != nil {
				return err
			}

			client, err := newClient(baseURL, timeout)
			if err != nil {
				return err
			}

			location, err := client.Put(ctx, string(input), deleteAfterRead)
			if err != nil {
				return err
			}

			_, err = fmt.Fprintln(cmd.OutOrStdout(), location)
			return err
		},
	}

	// The --file flag makes file-backed uploads explicit while the existing
	// positional argument remains available for backward compatibility.
	cmd.Flags().StringVarP(&filePath, "file", "f", "", "read upload content from file")
	cmd.Flags().StringVarP(&baseURL, "url", "u", cfg.baseURL, "base service URL")
	cmd.Flags().DurationVarP(&timeout, "timeout", "t", 30*time.Second, "HTTP timeout")
	cmd.Flags().BoolVarP(&deleteAfterRead, "delete-after-read", "d", false, "request delete-on-read behavior")

	return cmd
}

// normalizeIdentifier accepts either a bare object hash or a full Gisty URL and
// returns only the object hash so the client always builds the raw endpoint in a
// single consistent way.
func normalizeIdentifier(input string) (string, error) {
	trimmed := strings.TrimSpace(input)
	if trimmed == "" {
		return "", errors.New("empty identifier")
	}

	if !strings.Contains(trimmed, "://") {
		return strings.Trim(trimmed, "/"), nil
	}

	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("parse identifier URL: %w", err)
	}

	cleanPath := strings.Trim(parsed.Path, "/")
	if cleanPath == "" {
		return "", errors.New("identifier URL does not contain an object path")
	}

	segments := strings.Split(cleanPath, "/")
	if len(segments) == 0 {
		return "", errors.New("identifier URL does not contain an object path")
	}

	if segments[len(segments)-1] == "raw" {
		segments = segments[:len(segments)-1]
	}
	if len(segments) == 0 {
		return "", errors.New("identifier URL does not contain an object hash")
	}

	return segments[len(segments)-1], nil
}

// readPutInput centralizes the CLI's file-versus-stdin behavior so the Cobra
// command remains focused on argument binding and response handling.
func readPutInput(args []string, filePath string) ([]byte, error) {
	// Reject ambiguous input sources up front so the command does not silently
	// choose one path when the caller accidentally supplied two.
	if filePath != "" && len(args) > 0 {
		return nil, errors.New("cannot use --file with a positional input file")
	}

	if filePath != "" {
		input, err := os.ReadFile(filePath)
		if err != nil {
			return nil, fmt.Errorf("read input file: %w", err)
		}
		return input, nil
	}

	if len(args) == 0 || args[0] == "-" {
		input, err := io.ReadAll(osStdin)
		if err != nil {
			return nil, fmt.Errorf("read stdin: %w", err)
		}
		return input, nil
	}

	input, err := os.ReadFile(args[0])
	if err != nil {
		return nil, fmt.Errorf("read input file: %w", err)
	}
	return input, nil
}

// writeGetOutput keeps download-to-file behavior next to stdout behavior so the
// command can switch destinations without changing its network logic.
func writeGetOutput(stdout io.Writer, body string, filePath string) error {
	if filePath == "" {
		_, err := io.WriteString(stdout, body)
		return err
	}

	if err := os.WriteFile(filePath, []byte(body), 0o644); err != nil {
		return fmt.Errorf("write output file: %w", err)
	}

	return nil
}

// writeCommandHelp routes root help through the ANSI image layout and keeps
// subcommand help in a simpler single-column format.
func writeCommandHelp(cmd *cobra.Command, cfg *runtimeConfig) error {
	if cmd.Parent() == nil {
		return writeRootHelp(cmd, cfg)
	}

	_, err := io.WriteString(cmd.OutOrStdout(), renderSubcommandHelp(cmd))
	return err
}

// writeRootHelp renders the root help screen as two columns: ANSI image on the
// left and the textual command reference on the right.
func writeRootHelp(cmd *cobra.Command, cfg *runtimeConfig) error {
	layoutWidth := helpLayoutWidth(cmd.OutOrStdout())

	if layoutWidth < helpImageWidth {
		_, err := io.WriteString(cmd.OutOrStdout(), "\n"+renderRootHelpText(cmd, cfg, layoutWidth)+"\n")
		return err
	}

	textWidth := layoutWidth - helpImageWidth
	if textWidth < minimumTextWidth {
		_, err := io.WriteString(cmd.OutOrStdout(), renderRootHelpText(cmd, cfg, layoutWidth))
		return err
	}

	helpLines := renderRootHelpLines(cmd, cfg, textWidth)

	// The image renderer is intentionally best-effort. If decoding ever fails, we
	// still return a functional help screen rather than turning help into an error.
	imageLines, err := renderANSIImage(cfg.helpPNGBytes, helpImageWidth)
	if err != nil {
		_, writeErr := io.WriteString(cmd.OutOrStdout(), "\n"+renderRootHelpText(cmd, cfg, layoutWidth)+"\n")
		return writeErr
	}

	_, err = io.WriteString(cmd.OutOrStdout(), "\n"+joinHelpColumns(imageLines, helpImageWidth, helpLines, textWidth)+"\n")
	return err
}

// helpLayoutWidth returns the width budget to use for root help rendering.
func helpLayoutWidth(w io.Writer) int {
	if width, ok := detectTerminalWidth(w); ok {
		return width
	}

	return defaultHelpWidth
}

// renderRootHelpText builds the root help as a single wrapped text block for
// narrow terminals or when image rendering is unavailable.
func renderRootHelpText(cmd *cobra.Command, cfg *runtimeConfig, width int) string {
	return strings.Join(renderRootHelpLines(cmd, cfg, width), "\n") + "\n"
}

// renderRootHelpLines builds the textual right-hand column as pre-wrapped lines
// so the final layout stays within the supplied width budget.
func renderRootHelpLines(cmd *cobra.Command, cfg *runtimeConfig, width int) []string {
	lines := make([]string, 0, 32)

	lines = appendWrappedLine(lines, width, fmt.Sprintf("gisty is a CLI client for %s.", cfg.baseURL))
	lines = append(lines, "")
	lines = appendWrappedLine(lines, width, `It uploads text content with "gisty put" and retrieves raw content with "gisty get". Input can come from a file or stdin, and retrieval accepts either a bare object hash or a full Gisty URL.`)
	lines = append(lines, "")
	lines = append(lines, "Usage:")
	lines = append(lines, "  gisty [command]")
	lines = append(lines, "")
	lines = append(lines, "Available Commands:")

	for _, child := range visibleChildCommands(cmd) {
		lines = append(lines, "  "+child.Name())
		lines = appendWrappedIndentedLine(lines, width, "    ", child.Short)
	}

	lines = append(lines, "")
	lines = append(lines, "Flags:")
	flagUsage := strings.TrimSpace(cmd.Flags().FlagUsagesWrapped(width))
	if flagUsage != "" {
		for _, flagLine := range strings.Split(flagUsage, "\n") {
			lines = appendWrappedPreservingIndent(lines, width, flagLine)
		}
	}
	lines = append(lines, "")
	lines = appendWrappedLine(lines, width, `Use "gisty [command] --help" for more information about a command.`)

	return lines
}

// renderSubcommandHelp keeps non-root help simple and close to stock Cobra
// behavior without carrying the side-by-side artwork into every subcommand.
func renderSubcommandHelp(cmd *cobra.Command) string {
	description := cmd.Long
	if strings.TrimSpace(description) == "" {
		description = cmd.Short
	}

	lines := []string{
		strings.TrimSpace(description),
		"",
		"Usage:",
		"  " + cmd.UseLine(),
	}

	if len(cmd.Aliases) > 0 {
		lines = append(lines, "", "Aliases:", "  "+strings.Join(cmd.Aliases, ", "))
	}

	if cmd.Example != "" {
		lines = append(lines, "", "Examples:", cmd.Example)
	}

	flagUsage := strings.TrimRight(cmd.Flags().FlagUsagesWrapped(80), "\n")
	if flagUsage != "" {
		lines = append(lines, "", "Flags:", flagUsage)
	}

	return strings.Join(lines, "\n") + "\n"
}

// visibleChildCommands filters hidden commands and returns a sorted slice so the
// rendered help is deterministic across runs.
func visibleChildCommands(cmd *cobra.Command) []*cobra.Command {
	commands := make([]*cobra.Command, 0, len(cmd.Commands()))
	for _, child := range cmd.Commands() {
		if child.Hidden {
			continue
		}
		commands = append(commands, child)
	}

	sort.Slice(commands, func(i, j int) bool {
		return commands[i].Name() < commands[j].Name()
	})

	return commands
}

// renderANSIImage decodes whichever PNG asset is active for this run and
// delegates ANSI conversion to the ansipx library so the project uses the
// upstream renderer the user requested.
func renderANSIImage(pngBytes []byte, columns int) ([]string, error) {
	source, _, err := image.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		return nil, fmt.Errorf("decode PNG asset: %w", err)
	}

	opts := ansipx.DefaultOptions()
	opts.Width = columns
	opts.Height = columns
	opts.OutputAlpha = true
	opts.TrimAlpha = true
	opts.CharacterMode = ansipx.Unicode
	opts.UnicodeCharSet = ansipx.UnicodeHalf

	rendered, err := ansipx.Render(source, opts)
	if err != nil {
		return nil, fmt.Errorf("render PNG asset with ansipx: %w", err)
	}

	lines := strings.Split(strings.TrimRight(rendered, "\n"), "\n")
	if len(lines) == 1 && lines[0] == "" {
		return nil, errors.New("ansipx returned empty output for PNG asset")
	}

	return lines, nil
}

// visibleANSIWidth measures the printable width of the widest rendered ANSI
// line so the right-hand help column can be padded correctly.
func visibleANSIWidth(lines []string) int {
	width := 0
	for _, line := range lines {
		lineWidth := visibleCellWidth(line)
		if lineWidth > width {
			width = lineWidth
		}
	}

	return width
}

// stripANSI removes CSI-style escape sequences so layout calculations are based
// on visible terminal cells instead of raw byte length.
func stripANSI(input string) string {
	var output strings.Builder
	inEscape := false

	for index := 0; index < len(input); index++ {
		current := input[index]

		if inEscape {
			if current >= 0x40 && current <= 0x7e {
				inEscape = false
			}
			continue
		}

		if current == 0x1b && index+1 < len(input) && input[index+1] == '[' {
			inEscape = true
			index++
			continue
		}

		output.WriteByte(current)
	}

	return output.String()
}

// visibleCellWidth returns the number of printable terminal cells occupied by a
// string after ANSI escape sequences are removed. This uses rune count because
// the help art is rendered with Unicode block characters, which are one cell
// wide but occupy multiple bytes in UTF-8.
func visibleCellWidth(input string) int {
	return utf8.RuneCountInString(stripANSI(input))
}

// joinHelpColumns merges the ANSI art column and textual help column using
// Lip Gloss block layout so both columns respect the requested fixed width.
func joinHelpColumns(leftLines []string, leftWidth int, rightLines []string, rightWidth int) string {
	leftBlock := lipgloss.NewStyle().
		Width(leftWidth).
		Align(lipgloss.Left).
		Render(strings.Join(leftLines, "\n"))

	rightBlock := lipgloss.NewStyle().
		Width(rightWidth).
		Align(lipgloss.Left).
		Render(strings.Join(rightLines, "\n"))

	return lipgloss.JoinHorizontal(
		lipgloss.Top,
		leftBlock,
		rightBlock,
	) + "\n"
}

// appendWrappedLine wraps a plain paragraph to the fixed help column width.
func appendWrappedLine(lines []string, width int, text string) []string {
	return append(lines, wrapText(text, width)...)
}

// appendWrappedIndentedLine wraps a paragraph using a hanging indent so the
// first and subsequent lines stay aligned under command or flag headings.
func appendWrappedIndentedLine(lines []string, width int, indent string, text string) []string {
	return append(lines, wrapTextWithIndent(text, width, indent)...)
}

// appendWrappedPreservingIndent re-wraps a line while retaining its leading
// spaces so Cobra-style flag usage text still reads naturally in a narrow column.
func appendWrappedPreservingIndent(lines []string, width int, text string) []string {
	indentWidth := 0
	for indentWidth < len(text) && text[indentWidth] == ' ' {
		indentWidth++
	}

	indent := text[:indentWidth]
	content := strings.TrimSpace(text)
	if content == "" {
		return append(lines, "")
	}

	return append(lines, wrapTextWithIndent(content, width, indent)...)
}

// wrapText wraps text to the requested width without indentation.
func wrapText(text string, width int) []string {
	return wrapTextWithIndent(text, width, "")
}

// wrapTextWithIndent wraps text to a fixed width and prefixes each output line
// with the supplied indent. The indent counts against the width budget.
func wrapTextWithIndent(text string, width int, indent string) []string {
	if strings.TrimSpace(text) == "" {
		return []string{""}
	}

	words := strings.Fields(text)
	lines := make([]string, 0, len(words))
	current := indent

	for _, word := range words {
		candidate := word
		switch {
		case current == "":
			candidate = word
		case current == indent:
			candidate = current + word
		default:
			candidate = current + " " + word
		}

		if visibleCellWidth(candidate) <= width {
			current = candidate
			continue
		}

		if strings.TrimSpace(current) != "" {
			lines = append(lines, current)
		}

		current = indent + word
	}

	if strings.TrimSpace(current) != "" {
		lines = append(lines, current)
	}

	return lines
}
