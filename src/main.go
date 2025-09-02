package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	openai "github.com/openai/openai-go/v2"
	"github.com/openai/openai-go/v2/option"
)

// ====== 固定設定（必要ならここだけ触る） ======
const (
	model         = openai.ChatModelGPT5Nano // モデル固定（SDKの定数）
	maxFileBytes  = int64(100_000)           // 1ファイルのサイズ上限（Index上のblobサイズ）
	maxTotalBytes = 50_000                   // プロンプト総量上限
	perFileChars  = 2000                     // 各ファイルで取り込むパッチ文字数上限
)

// 厳密な除外パターン：ビルド成果物、依存関係、ログ、キャッシュファイルなどを除外
var excludeRe = regexp.MustCompile(`(?i)` + // 大文字小文字を区別しない
	`^(.*/)?` + // オプションのディレクトリプレフィックス
	`(` +
	// ビルド/出力ディレクトリ
	`(dist|build|out|target)/` +
	// 依存関係ディレクトリ
	`|vendor/|node_modules/|__pycache__/|\.nuget/` +
	// バージョン管理
	`|\.git/|\.svn/|\.hg/` +
	// IDE/エディタファイル
	`|\.vscode/|\.idea/|\.vs/|\.settings/|\.project|\.classpath` +
	// OS固有ファイル
	`|\.DS_Store|Thumbs\.db|desktop\.ini` +
	// ログファイル
	`|.*\.log$|npm-debug\.log\*|yarn-error\.log\*` +
	// ロックファイル
	`|.*\.lock$|package-lock\.json$|yarn\.lock$|composer\.lock$` +
	// 圧縮/アーカイブ
	`|.*\.zip$|.*\.tar\.gz$|.*\.rar$|.*\.7z$` +
	// バイナリ/実行ファイル
	`|.*\.exe$|.*\.dll$|.*\.so$|.*\.dylib$|.*\.app$` +
	// ソースマップ/ミニファイ
	`|.*\.map$|.*\.min\.[a-z]+$` +
	// 一時/キャッシュファイル
	`|.*\.tmp$|.*\.temp$|.*\.cache$|.*\.bak$` +
	// 設定/環境ファイル
	`|\.env$|\.env\..*|\.config$|\.conf$` +
	// ドキュメント生成
	`|docs/|javadoc/|doxygen/` +
	// テスト結果/カバレッジ
	`|coverage/|\.nyc_output/|test-results/` +
	// パッケージング
	`|pkg/|\.pkg/` +
	`)$`)

// ========== デバッグログ ==========
func debugLog(format string, args ...interface{}) {
	if os.Getenv("COMMIT_AI_DEBUG") == "1" {
		// Gitフック時はログをファイルに出力
		if len(os.Args) >= 2 && os.Args[1] != "stdout" {
			logFile := "/tmp/commit_ai_debug.log"
			if f, err := os.OpenFile(logFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644); err == nil {
				fmt.Fprintf(f, "[DEBUG] "+format+"\n", args...)
				f.Close()
			}
		}
		// 通常時はstderrに出力
		fmt.Fprintf(os.Stderr, "[DEBUG] "+format+"\n", args...)
	}
}

// ========== ユーティリティ ==========
func runGit(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Env = os.Environ()
	// ワーキングディレクトリをプロジェクトルートに設定
	cwd, _ := os.Getwd()
	cmd.Dir = cwd
	debugLog("Running git command: git %v (cwd: %s)", args, cwd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		debugLog("Git command failed: %v, output: %s", err, string(out))
		return out, errors.New(strings.TrimSpace(string(out)))
	}
	debugLog("Git command succeeded, output length: %d", len(out))
	return out, nil
}

func blobSizeInIndex(ctx context.Context, path string) (int64, error) {
	out, err := runGit(ctx, "ls-files", "-s", "--", path)
	if err != nil || len(out) == 0 {
		return 0, err
	}
	// 例: "100644 e69de29bb... 0\tpath with space"
	parts := strings.SplitN(strings.TrimSpace(string(out)), "\t", 2)
	if len(parts) == 0 {
		return 0, errors.New("unexpected ls-files format")
	}
	fields := strings.Fields(parts[0])
	if len(fields) < 2 {
		return 0, errors.New("no sha")
	}
	sha := fields[1]
	sizeOut, err := runGit(ctx, "cat-file", "-s", sha)
	if err != nil {
		return 0, err
	}
	n, _ := strconv.ParseInt(strings.TrimSpace(string(sizeOut)), 10, 64)
	return n, nil
}

func hasNonCommentContent(path string) bool {
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	for _, ln := range strings.Split(string(b), "\n") {
		s := strings.TrimSpace(ln)
		if s == "" || strings.HasPrefix(s, "#") {
			continue
		}
		return true
	}
	return false
}

// ========== 差分収集（サイズ/バイナリ除外込み） ==========
func collectPrompt(ctx context.Context) (string, error) {
	debugLog("Collecting staged changes...")

	// 改行区切り numstat: (add, del, path) の3つで1行
	raw, err := runGit(ctx, "diff", "--cached", "--numstat")
	if err != nil {
		debugLog("ERROR: git diff --cached failed: %v", err)
		return "", err
	}
	if len(raw) == 0 {
		debugLog("No staged changes found")
		return "", nil
	}
	// numstatの出力を安全にパース
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	debugLog("Numstat lines count: %d", len(lines))

	var b strings.Builder
	b.WriteString("次の差分から、1行の簡潔なConventional Commits形式のコミットメッセージを日本語で作成してください。複数ファイルの場合は主旨を要約し、1行のみを返してください。\n")

	total := 0
	fileCount := 0

	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		debugLog("Processing line: %q", line)

		// タブ区切りでパース
		fields := strings.Split(line, "\t")
		if len(fields) != 3 {
			debugLog("Skipping invalid line format: %q", line)
			continue
		}

		add := fields[0]
		del := fields[1]
		path := fields[2]

		debugLog("Parsed - add:%s, del:%s, path:%s", add, del, path)

		if excludeRe.MatchString(path) {
			debugLog("Excluding file (matches exclude pattern): %s", path)
			continue
		}
		// バイナリは numstat が '-' になる
		if add == "-" || del == "-" {
			debugLog("Excluding file (binary): %s", path)
			continue
		}
		// Index上のblobサイズでフィルタ
		if sz, err := blobSizeInIndex(ctx, path); err == nil && sz > maxFileBytes {
			debugLog("Excluding file (too large: %d bytes): %s", sz, path)
			continue
		}
		patch, err := runGit(ctx, "diff", "--cached", "--unified=0", "--no-color", "--", path)
		if err != nil {
			debugLog("Failed to get diff for %s: %v", path, err)
			continue
		}
		if len(patch) == 0 {
			debugLog("No diff content for: %s", path)
			continue
		}
		if len(patch) > perFileChars {
			debugLog("Truncating diff for %s (from %d to %d chars)", path, len(patch), perFileChars)
			patch = patch[:perFileChars]
		}
		if total+len(patch) > maxTotalBytes {
			debugLog("Reached max total bytes (%d), stopping", maxTotalBytes)
			break
		}
		b.WriteString("\n--- file: " + path + "\n")
		b.Write(patch)
		total += len(patch)
		fileCount++
		debugLog("Added file to prompt: %s (%d chars)", path, len(patch))
	}
	debugLog("Processed %d files, total prompt length: %d", fileCount, total)

	if total == 0 {
		debugLog("No files to process after filtering")
		return "", nil
	}
	return b.String(), nil
}

// ========== メイン ==========
func main() {
	debugLog("Commit AI started with args: %v", os.Args)
	debugLog("Environment variables: OPENAI_API_KEY=%s, COMMIT_AI_DEBUG=%s, COMMIT_AI_FORCE=%s",
		os.Getenv("OPENAI_API_KEY") != "", os.Getenv("COMMIT_AI_DEBUG"), os.Getenv("COMMIT_AI_FORCE"))
	debugLog("Current working directory: %s", func() string {
		if cwd, err := os.Getwd(); err == nil {
			return cwd
		}
		return "unknown"
	}())

	// 引数: <msg_file> <commit_source> [<sha1>]
	// または: stdout (手動テスト用)
	stdoutMode := false
	if len(os.Args) >= 2 && os.Args[1] == "stdout" {
		stdoutMode = true
		debugLog("Running in stdout mode for manual testing")
	}

	if !stdoutMode && len(os.Args) < 2 {
		debugLog("ERROR: Insufficient arguments (need at least 2, got %d)", len(os.Args))
		fmt.Println("Usage:")
		fmt.Println("  For git hook: <msg_file> <commit_source> [<sha1>]")
		fmt.Println("  For manual test: stdout")
		return
	}

	var msgFile string
	var commitSource string
	if !stdoutMode {
		msgFile = os.Args[1]
		commitSource = ""
		if len(os.Args) >= 3 {
			commitSource = os.Args[2]
		}
		debugLog("Message file: %s, Commit source: %s", msgFile, commitSource)
	}

	// -m 指定や既存メッセージがあれば尊重（上書きしたいならここを外す）
	// stdoutModeの場合はこのチェックをスキップ
	// COMMIT_AI_FORCE=1 が設定されている場合は強制的に処理を続行
	forceMode := os.Getenv("COMMIT_AI_FORCE") == "1"

	if !stdoutMode && !forceMode {
		if commitSource == "message" {
			debugLog("SKIP: Commit source is 'message' (manual commit message specified)")
			return
		}
		if hasNonCommentContent(msgFile) {
			debugLog("SKIP: Message file already has content")
			return
		}
	} else if forceMode && commitSource == "message" {
		debugLog("FORCE: Ignoring commit source 'message' due to COMMIT_AI_FORCE=1")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	prompt, err := collectPrompt(ctx)
	if err != nil {
		debugLog("ERROR: Failed to collect prompt: %v", err)
		return
	}
	if strings.TrimSpace(prompt) == "" {
		debugLog("SKIP: No staged changes found or all files excluded")
		return
	}
	debugLog("Prompt collected successfully (length: %d)", len(prompt))

	apiKey := os.Getenv("OPENAI_API_KEY")
	if apiKey == "" {
		debugLog("ERROR: OPENAI_API_KEY environment variable is not set")
		return
	}
	debugLog("API key found (length: %d)", len(apiKey))
	client := openai.NewClient(option.WithAPIKey(apiKey))

	// 公式SDKの Chat Completions を利用（READMEのパターン） :contentReference[oaicite:1]{index=1}
	debugLog("Calling OpenAI API with model: %s", model)
	resp, err := client.Chat.Completions.New(ctx, openai.ChatCompletionNewParams{
		Model:    model,
		Messages: []openai.ChatCompletionMessageParamUnion{openai.SystemMessage("あなたは優れたGitコミットメッセージライターです。出力は1行のみ。コードフェンス禁止。"), openai.UserMessage(prompt)},
		// 温度などを詰めたい場合は openai.Float(0.2) のように指定できます
	})
	if err != nil {
		debugLog("ERROR: OpenAI API call failed: %v", err)
		return
	}
	if len(resp.Choices) == 0 {
		debugLog("ERROR: No choices returned from OpenAI API")
		return
	}
	debugLog("OpenAI API call successful")

	msg := strings.TrimSpace(resp.Choices[0].Message.Content)
	debugLog("Raw AI response: %q", msg)

	if i := strings.IndexByte(msg, '\n'); i >= 0 {
		msg = msg[:i]
		debugLog("Trimmed message after newline: %q", msg)
	}
	if msg == "" {
		debugLog("ERROR: Generated message is empty")
		return
	}

	debugLog("Final commit message: %q", msg)

	if stdoutMode {
		// 手動テストモード: 標準出力に出力
		fmt.Println(msg)
		debugLog("SUCCESS: Commit message printed to stdout")
	} else {
		// Gitフックモード: ファイルに書き込み
		err = os.WriteFile(msgFile, []byte(msg+"\n"), 0o644)
		if err != nil {
			debugLog("ERROR: Failed to write message file: %v", err)
		} else {
			debugLog("SUCCESS: Commit message written to file")
		}
	}
}
