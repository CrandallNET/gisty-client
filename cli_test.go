package main

import (
	"context"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNormalizeIdentifier(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "bare hash",
			input: "abc123",
			want:  "abc123",
		},
		{
			name:  "browser URL",
			input: "https://gisty.link/abc123?reveal=false",
			want:  "abc123",
		},
		{
			name:  "raw URL",
			input: "https://gisty.link/abc123/raw",
			want:  "abc123",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := normalizeIdentifier(tt.input)
			if err != nil {
				t.Fatalf("normalizeIdentifier returned error: %v", err)
			}

			if got != tt.want {
				t.Fatalf("normalizeIdentifier = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRunPutAndGet(t *testing.T) {

	const (
		objectID   = "abc123"
		objectBody = "payload"
	)

	originalTransport := httpTransport
	httpTransport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
		switch {
		case request.Method == http.MethodPost && request.URL.Path == "/create":
			bodyBytes, err := io.ReadAll(request.Body)
			if err != nil {
				t.Fatalf("ReadAll request body error: %v", err)
			}
			if got := string(bodyBytes); got != "deleteAfterRead=on&textInput=payload" {
				t.Fatalf("encoded form body = %q, want %q", got, "deleteAfterRead=on&textInput=payload")
			}

			return &http.Response{
				StatusCode: http.StatusMovedPermanently,
				Header: http.Header{
					"Location": []string{"/" + objectID + "?reveal=false"},
				},
				Body: io.NopCloser(strings.NewReader("")),
			}, nil
		case request.Method == http.MethodGet && request.URL.Path == "/"+objectID+"/raw":
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(objectBody)),
			}, nil
		default:
			t.Fatalf("unexpected request: %s %s", request.Method, request.URL.String())
			return nil, nil
		}
	})
	defer func() {
		httpTransport = originalTransport
	}()

	stdout := &strings.Builder{}
	stderr := &strings.Builder{}

	oldStdin := stdinSwap(strings.NewReader(objectBody))
	defer oldStdin()

	err := run(context.Background(), []string{"put", "-u", "https://example.test", "-d"}, stdout, stderr)
	if err != nil {
		t.Fatalf("run put returned error: %v", err)
	}

	gotURL := strings.TrimSpace(stdout.String())
	if gotURL != "https://example.test/"+objectID+"?reveal=false" {
		t.Fatalf("put output = %q, want %q", gotURL, "https://example.test/"+objectID+"?reveal=false")
	}

	stdout.Reset()

	err = run(context.Background(), []string{"get", "-u", "https://example.test", gotURL}, stdout, stderr)
	if err != nil {
		t.Fatalf("run get returned error: %v", err)
	}

	if stdout.String() != objectBody {
		t.Fatalf("get output = %q, want %q", stdout.String(), objectBody)
	}
}

func TestRunPutReadsInputFromShortFileFlag(t *testing.T) {

	const objectBody = "payload from file"

	inputPath := filepath.Join(t.TempDir(), "input.txt")
	if err := os.WriteFile(inputPath, []byte(objectBody), 0o644); err != nil {
		t.Fatalf("WriteFile input error: %v", err)
	}

	originalTransport := httpTransport
	httpTransport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
		if request.Method != http.MethodPost || request.URL.Path != "/create" {
			t.Fatalf("unexpected request: %s %s", request.Method, request.URL.String())
		}

		bodyBytes, err := io.ReadAll(request.Body)
		if err != nil {
			t.Fatalf("ReadAll request body error: %v", err)
		}
		if got := string(bodyBytes); got != "textInput=payload+from+file" {
			t.Fatalf("encoded form body = %q, want %q", got, "textInput=payload+from+file")
		}

		return &http.Response{
			StatusCode: http.StatusMovedPermanently,
			Header: http.Header{
				"Location": []string{"/abc123?reveal=false"},
			},
			Body: io.NopCloser(strings.NewReader("")),
		}, nil
	})
	defer func() {
		httpTransport = originalTransport
	}()

	stdout := &strings.Builder{}
	stderr := &strings.Builder{}

	err := run(context.Background(), []string{"put", "-u", "https://example.test", "-t", "45s", "-f", inputPath}, stdout, stderr)
	if err != nil {
		t.Fatalf("run put returned error: %v", err)
	}
}

func TestRunGetWritesOutputToShortFileFlag(t *testing.T) {

	const objectBody = "payload written to file"

	outputPath := filepath.Join(t.TempDir(), "output.txt")

	originalTransport := httpTransport
	httpTransport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
		if request.Method != http.MethodGet || request.URL.Path != "/abc123/raw" {
			t.Fatalf("unexpected request: %s %s", request.Method, request.URL.String())
		}

		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(objectBody)),
		}, nil
	})
	defer func() {
		httpTransport = originalTransport
	}()

	stdout := &strings.Builder{}
	stderr := &strings.Builder{}

	err := run(context.Background(), []string{"get", "-u", "https://example.test", "-t", "45s", "-f", outputPath, "abc123"}, stdout, stderr)
	if err != nil {
		t.Fatalf("run get returned error: %v", err)
	}

	if stdout.Len() != 0 {
		t.Fatalf("get stdout = %q, want empty when writing to file", stdout.String())
	}

	outputBytes, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatalf("ReadFile output error: %v", err)
	}
	if string(outputBytes) != objectBody {
		t.Fatalf("output file contents = %q, want %q", string(outputBytes), objectBody)
	}
}

func TestRunPutRejectsFileFlagWithPositionalFile(t *testing.T) {
	stdout := &strings.Builder{}
	stderr := &strings.Builder{}

	err := run(context.Background(), []string{"put", "--file", "from-flag.txt", "from-arg.txt"}, stdout, stderr)
	if err == nil {
		t.Fatal("run put returned nil error, want conflict error")
	}
	if !strings.Contains(err.Error(), "cannot use --file with a positional input file") {
		t.Fatalf("run put error = %q, want conflict message", err)
	}
}

func TestRunPutWithFileFlagAndGetToFile(t *testing.T) {

	const (
		objectID   = "file123"
		objectBody = "payload-from-file"
	)

	tempDir := t.TempDir()
	inputPath := filepath.Join(tempDir, "input.txt")
	outputPath := filepath.Join(tempDir, "output.txt")

	if err := os.WriteFile(inputPath, []byte(objectBody), 0o644); err != nil {
		t.Fatalf("WriteFile input error: %v", err)
	}

	originalTransport := httpTransport
	httpTransport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
		switch {
		case request.Method == http.MethodPost && request.URL.Path == "/create":
			bodyBytes, err := io.ReadAll(request.Body)
			if err != nil {
				t.Fatalf("ReadAll request body error: %v", err)
			}
			if got := string(bodyBytes); got != "textInput=payload-from-file" {
				t.Fatalf("encoded form body = %q, want %q", got, "textInput=payload-from-file")
			}

			return &http.Response{
				StatusCode: http.StatusMovedPermanently,
				Header: http.Header{
					"Location": []string{"/" + objectID},
				},
				Body: io.NopCloser(strings.NewReader("")),
			}, nil
		case request.Method == http.MethodGet && request.URL.Path == "/"+objectID+"/raw":
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(objectBody)),
			}, nil
		default:
			t.Fatalf("unexpected request: %s %s", request.Method, request.URL.String())
			return nil, nil
		}
	})
	defer func() {
		httpTransport = originalTransport
	}()

	stdout := &strings.Builder{}
	stderr := &strings.Builder{}

	err := run(context.Background(), []string{"put", "--url", "https://example.test", "--file", inputPath}, stdout, stderr)
	if err != nil {
		t.Fatalf("run put --file returned error: %v", err)
	}

	gotURL := strings.TrimSpace(stdout.String())
	if gotURL != "https://example.test/"+objectID {
		t.Fatalf("put --file output = %q, want %q", gotURL, "https://example.test/"+objectID)
	}

	stdout.Reset()

	err = run(context.Background(), []string{"get", "--url", "https://example.test", "--file", outputPath, gotURL}, stdout, stderr)
	if err != nil {
		t.Fatalf("run get --file returned error: %v", err)
	}

	if stdout.Len() != 0 {
		t.Fatalf("get --file wrote to stdout = %q, want empty", stdout.String())
	}

	written, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatalf("ReadFile output error: %v", err)
	}
	if string(written) != objectBody {
		t.Fatalf("get --file wrote %q, want %q", string(written), objectBody)
	}
}

func TestRunPutRejectsAmbiguousFileSources(t *testing.T) {
	stdout := &strings.Builder{}
	stderr := &strings.Builder{}

	err := run(context.Background(), []string{"put", "--file", "flag.txt", "positional.txt"}, stdout, stderr)
	if err == nil {
		t.Fatalf("run put with both --file and positional file returned nil error")
	}
	if !strings.Contains(err.Error(), "cannot use --file with a positional input file") {
		t.Fatalf("unexpected error = %q", err.Error())
	}
}

func TestRunUsesConfiguredURLWhenFlagIsUnset(t *testing.T) {
	restoreConfig := installTestConfigEnvironment(t)
	defer restoreConfig()

	writeTestConfigFile(t, "gisty.yaml", "url: https://config.example.test\n")

	const objectBody = "payload from config URL"

	originalTransport := httpTransport
	httpTransport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
		if request.URL.Host != "config.example.test" {
			t.Fatalf("request host = %q, want %q", request.URL.Host, "config.example.test")
		}
		if request.Method != http.MethodGet || request.URL.Path != "/abc123/raw" {
			t.Fatalf("unexpected request: %s %s", request.Method, request.URL.String())
		}

		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(objectBody)),
		}, nil
	})
	defer func() {
		httpTransport = originalTransport
	}()

	stdout := &strings.Builder{}
	stderr := &strings.Builder{}

	err := run(context.Background(), []string{"get", "abc123"}, stdout, stderr)
	if err != nil {
		t.Fatalf("run get returned error: %v", err)
	}

	if stdout.String() != objectBody {
		t.Fatalf("get output = %q, want %q", stdout.String(), objectBody)
	}
}

func TestRunURLFlagOverridesConfiguredURL(t *testing.T) {
	restoreConfig := installTestConfigEnvironment(t)
	defer restoreConfig()

	writeTestConfigFile(t, "gisty.yaml", "url: https://config.example.test\n")

	const objectBody = "payload from explicit URL"

	originalTransport := httpTransport
	httpTransport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
		if request.URL.Host != "flag.example.test" {
			t.Fatalf("request host = %q, want %q", request.URL.Host, "flag.example.test")
		}
		if request.Method != http.MethodGet || request.URL.Path != "/abc123/raw" {
			t.Fatalf("unexpected request: %s %s", request.Method, request.URL.String())
		}

		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(objectBody)),
		}, nil
	})
	defer func() {
		httpTransport = originalTransport
	}()

	stdout := &strings.Builder{}
	stderr := &strings.Builder{}

	err := run(context.Background(), []string{"get", "-u", "https://flag.example.test", "abc123"}, stdout, stderr)
	if err != nil {
		t.Fatalf("run get returned error: %v", err)
	}

	if stdout.String() != objectBody {
		t.Fatalf("get output = %q, want %q", stdout.String(), objectBody)
	}
}

func TestRootHelpIncludesANSIImageAndCommands(t *testing.T) {
	stdout := &strings.Builder{}
	stderr := &strings.Builder{}

	originalDetect := detectTerminalWidth
	detectTerminalWidth = func(io.Writer) (int, bool) {
		return 80, true
	}
	defer func() {
		detectTerminalWidth = originalDetect
	}()

	err := run(context.Background(), []string{"help"}, stdout, stderr)
	if err != nil {
		t.Fatalf("run help returned error: %v", err)
	}

	output := stdout.String()
	if !strings.HasPrefix(output, "\n") {
		t.Fatalf("help output did not start with a blank line")
	}
	if !strings.HasSuffix(output, "\n\n") {
		t.Fatalf("help output did not end with a blank line")
	}
	if !strings.Contains(output, "\x1b[48;2;") {
		t.Fatalf("help output did not contain ANSI background color escape sequences")
	}
	imageLines, err := renderANSIImage(happyPNGBytes, helpImageWidth)
	if err != nil {
		t.Fatalf("renderANSIImage returned error: %v", err)
	}
	if len(imageLines) == 0 {
		t.Fatalf("renderANSIImage returned no lines")
	}
	if got := visibleANSIWidth(imageLines); got > helpImageWidth {
		t.Fatalf("help image visible width = %d, want at most %d", got, helpImageWidth)
	}
	body := strings.Trim(output, "\n")
	for _, line := range strings.Split(body, "\n") {
		if got := visibleCellWidth(line); got != 80 {
			t.Fatalf("help line visible width = %d, want %d; line=%q", got, 80, stripANSI(line))
		}
	}
	if strings.Contains(output, "|") {
		t.Fatalf("help output still contains visible pipe borders")
	}
	if !strings.Contains(output, "Available Commands:") {
		t.Fatalf("help output did not contain command listing")
	}
	if !strings.Contains(output, "  get") || !strings.Contains(output, "    Download raw content from Gisty") {
		t.Fatalf("help output did not contain wrapped get command summary")
	}
	if !strings.Contains(output, "  put") || !strings.Contains(output, "    Upload content to Gisty") {
		t.Fatalf("help output did not contain wrapped put command summary")
	}
	if !strings.Contains(output, "    Help about any command") {
		t.Fatalf("help output did not contain wrapped help command summary")
	}
}

func TestRootHelpSkipsImageOnNarrowTerminal(t *testing.T) {
	stdout := &strings.Builder{}
	stderr := &strings.Builder{}

	originalDetect := detectTerminalWidth
	detectTerminalWidth = func(io.Writer) (int, bool) {
		return 30, true
	}
	defer func() {
		detectTerminalWidth = originalDetect
	}()

	err := run(context.Background(), []string{"help"}, stdout, stderr)
	if err != nil {
		t.Fatalf("run help returned error: %v", err)
	}

	output := stdout.String()
	if !strings.HasPrefix(output, "\n") {
		t.Fatalf("narrow help output did not start with a blank line")
	}
	if !strings.HasSuffix(output, "\n\n") {
		t.Fatalf("narrow help output did not end with a blank line")
	}
	if strings.Contains(output, "\x1b[48;2;") {
		t.Fatalf("narrow help output should not contain ANSI image render")
	}
	body := strings.Trim(output, "\n")
	for _, line := range strings.Split(body, "\n") {
		if got := visibleCellWidth(line); got > 30 {
			t.Fatalf("narrow help line visible width = %d, want <= %d; line=%q", got, 30, stripANSI(line))
		}
	}
	if !strings.Contains(output, "Available Commands:") {
		t.Fatalf("narrow help output did not contain command listing")
	}
}

func TestLoadRuntimeConfigUsesHighestPrecedenceFile(t *testing.T) {
	restoreConfig := installTestConfigEnvironment(t)
	defer restoreConfig()

	homeDir, err := currentUserHomeDirectory()
	if err != nil {
		t.Fatalf("currentUserHomeDirectory returned error: %v", err)
	}

	cwdPNGPath := writeTestPNG(t, testPNGColor{red: 255, alpha: 255})
	homeConfigPNGPath := writeNamedTestPNG(t, filepath.Join(homeDir, ".config/gisty", "home-config.png"), testPNGColor{green: 255, alpha: 255})
	legacyHomePNGPath := writeNamedTestPNG(t, filepath.Join(homeDir, "legacy-home.png"), testPNGColor{blue: 255, alpha: 255})

	writeTestConfigFile(t, "gisty.yaml", "url: https://cwd.example.test\nhappy_png: "+filepath.Base(cwdPNGPath)+"\n")
	writeNamedTestFile(t, filepath.Join(homeDir, ".config/gisty", "gisty.yaml"), "url: https://xdg.example.test\nhappy_png: "+filepath.Base(homeConfigPNGPath)+"\n")
	writeNamedTestFile(t, filepath.Join(homeDir, ".gisty.yaml"), "url: https://legacy.example.test\nhappy_png: "+filepath.Base(legacyHomePNGPath)+"\n")

	cfg, err := loadRuntimeConfig()
	if err != nil {
		t.Fatalf("loadRuntimeConfig returned error: %v", err)
	}

	if cfg.baseURL != "https://cwd.example.test" {
		t.Fatalf("baseURL = %q, want %q", cfg.baseURL, "https://cwd.example.test")
	}

	expectedPNGBytes, err := os.ReadFile(cwdPNGPath)
	if err != nil {
		t.Fatalf("ReadFile cwd PNG error: %v", err)
	}
	if string(cfg.helpPNGBytes) != string(expectedPNGBytes) {
		t.Fatal("helpPNGBytes did not come from the highest-precedence config file")
	}
}

func TestLoadRuntimeConfigFallsBackThroughHomeLocations(t *testing.T) {
	restoreConfig := installTestConfigEnvironment(t)
	defer restoreConfig()

	homeDir, err := currentUserHomeDirectory()
	if err != nil {
		t.Fatalf("currentUserHomeDirectory returned error: %v", err)
	}

	homeConfigPNGPath := writeNamedTestPNG(t, filepath.Join(homeDir, ".config/gisty", "home-config.png"), testPNGColor{green: 255, alpha: 255})
	writeNamedTestFile(t, filepath.Join(homeDir, ".config/gisty", "gisty.yaml"), "url: https://xdg.example.test\nhappy_png: "+filepath.Base(homeConfigPNGPath)+"\n")

	cfg, err := loadRuntimeConfig()
	if err != nil {
		t.Fatalf("loadRuntimeConfig returned error: %v", err)
	}

	if cfg.baseURL != "https://xdg.example.test" {
		t.Fatalf("baseURL = %q, want %q", cfg.baseURL, "https://xdg.example.test")
	}

	expectedPNGBytes, err := os.ReadFile(homeConfigPNGPath)
	if err != nil {
		t.Fatalf("ReadFile home PNG error: %v", err)
	}
	if string(cfg.helpPNGBytes) != string(expectedPNGBytes) {
		t.Fatal("helpPNGBytes did not come from the XDG config file")
	}
}

func TestLoadRuntimeConfigFallsBackToLegacyHomeFile(t *testing.T) {
	restoreConfig := installTestConfigEnvironment(t)
	defer restoreConfig()

	homeDir, err := currentUserHomeDirectory()
	if err != nil {
		t.Fatalf("currentUserHomeDirectory returned error: %v", err)
	}

	legacyHomePNGPath := writeNamedTestPNG(t, filepath.Join(homeDir, "legacy-home.png"), testPNGColor{blue: 255, alpha: 255})
	writeNamedTestFile(t, filepath.Join(homeDir, ".gisty.yaml"), "url: https://legacy.example.test\nhappy_png: "+filepath.Base(legacyHomePNGPath)+"\n")

	cfg, err := loadRuntimeConfig()
	if err != nil {
		t.Fatalf("loadRuntimeConfig returned error: %v", err)
	}

	if cfg.baseURL != "https://legacy.example.test" {
		t.Fatalf("baseURL = %q, want %q", cfg.baseURL, "https://legacy.example.test")
	}

	expectedPNGBytes, err := os.ReadFile(legacyHomePNGPath)
	if err != nil {
		t.Fatalf("ReadFile legacy home PNG error: %v", err)
	}
	if string(cfg.helpPNGBytes) != string(expectedPNGBytes) {
		t.Fatal("helpPNGBytes did not come from the legacy home config file")
	}
}

func TestRootHelpUsesConfiguredURLInDescription(t *testing.T) {
	restoreConfig := installTestConfigEnvironment(t)
	defer restoreConfig()

	writeTestConfigFile(t, "gisty.yaml", "url: https://config.example.test\n")

	stdout := &strings.Builder{}
	stderr := &strings.Builder{}

	originalDetect := detectTerminalWidth
	detectTerminalWidth = func(io.Writer) (int, bool) {
		return 30, true
	}
	defer func() {
		detectTerminalWidth = originalDetect
	}()

	err := run(context.Background(), []string{"help"}, stdout, stderr)
	if err != nil {
		t.Fatalf("run help returned error: %v", err)
	}

	helpOutput := stdout.String()
	if !strings.Contains(helpOutput, "https://config.example.test.") {
		t.Fatalf("help output did not include configured URL: %q", stdout.String())
	}
}

// roundTripFunc turns a plain function into an HTTP transport implementation so
// tests can assert exact request construction without opening network sockets.
type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return fn(request)
}

// stdinSwap temporarily replaces process stdin so command tests can exercise the
// same code path the real CLI uses when reading piped content.
func stdinSwap(reader *strings.Reader) func() {
	original := osStdin
	osStdin = reader
	return func() {
		osStdin = original
	}
}

// testPNGColor keeps the tiny PNG helper inputs explicit so each test can
// choose a distinct image payload without hand-authoring raw binary literals.
type testPNGColor struct {
	red   uint8
	green uint8
	blue  uint8
	alpha uint8
}

// installTestConfigEnvironment redirects config discovery into a test-owned
// temporary tree so config precedence can be exercised without touching the
// developer's real working directory or HOME directory.
func installTestConfigEnvironment(t *testing.T) func() {
	t.Helper()

	tempDir := t.TempDir()
	homeDir := filepath.Join(tempDir, "home")
	cwdDir := filepath.Join(tempDir, "cwd")

	if err := os.MkdirAll(homeDir, 0o755); err != nil {
		t.Fatalf("MkdirAll homeDir error: %v", err)
	}
	if err := os.MkdirAll(cwdDir, 0o755); err != nil {
		t.Fatalf("MkdirAll cwdDir error: %v", err)
	}

	originalCWDResolver := currentWorkingDirectory
	originalHomeResolver := currentUserHomeDirectory

	currentWorkingDirectory = func() (string, error) {
		return cwdDir, nil
	}
	currentUserHomeDirectory = func() (string, error) {
		return homeDir, nil
	}

	return func() {
		currentWorkingDirectory = originalCWDResolver
		currentUserHomeDirectory = originalHomeResolver
	}
}

// writeTestConfigFile writes a config file relative to the test-controlled
// working directory so precedence tests can install local overrides tersely.
func writeTestConfigFile(t *testing.T, relativePath string, content string) string {
	t.Helper()

	cwdDir, err := currentWorkingDirectory()
	if err != nil {
		t.Fatalf("currentWorkingDirectory returned error: %v", err)
	}

	return writeNamedTestFile(t, filepath.Join(cwdDir, relativePath), content)
}

// writeNamedTestFile creates parent directories as needed because several of
// the supported config locations live under nested home-directory paths.
func writeNamedTestFile(t *testing.T, path string, content string) string {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll parent dir error: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile %s error: %v", path, err)
	}

	return path
}

// writeTestPNG emits a tiny valid PNG into the test-controlled working
// directory so config files can reference it with a relative path.
func writeTestPNG(t *testing.T, fill testPNGColor) string {
	t.Helper()

	cwdDir, err := currentWorkingDirectory()
	if err != nil {
		t.Fatalf("currentWorkingDirectory returned error: %v", err)
	}

	return writeNamedTestPNG(t, filepath.Join(cwdDir, "override.png"), fill)
}

// writeNamedTestPNG generates a 1x1 PNG so config tests can verify file loading
// and relative-path resolution without checking in additional fixture assets.
func writeNamedTestPNG(t *testing.T, path string, fill testPNGColor) string {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll PNG parent dir error: %v", err)
	}

	file, err := os.Create(path)
	if err != nil {
		t.Fatalf("Create PNG file error: %v", err)
	}
	defer file.Close()

	imageBuffer := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	imageBuffer.Set(0, 0, color.NRGBA{
		R: fill.red,
		G: fill.green,
		B: fill.blue,
		A: fill.alpha,
	})

	if err := png.Encode(file, imageBuffer); err != nil {
		t.Fatalf("png.Encode error: %v", err)
	}

	return path
}
