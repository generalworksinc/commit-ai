package main

import (
	"bytes"
	"context"
	"errors"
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

var excludeRe = regexp.MustCompile(`(^|/)(dist|build|vendor|node_modules)/|\.lock$|\.min\.[^/]+$|\.map$`)

// ========== ユーティリティ ==========
func runGit(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Env = os.Environ()
	out, err := cmd.CombinedOutput()
	if err != nil {
		return out, errors.New(strings.TrimSpace(string(out)))
	}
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
	// NUL区切り numstat: (add, del, path) の3つで1セット
	raw, err := runGit(ctx, "diff", "--cached", "--numstat", "-z")
	if err != nil || len(raw) == 0 {
		return "", nil
	}
	parts := bytes.Split(raw, []byte{0})

	var b strings.Builder
	b.WriteString("次の差分から、1行の簡潔なConventional Commits形式のコミットメッセージを日本語で作成してください。複数ファイルの場合は主旨を要約し、1行のみを返してください。\n")

	total := 0
	for i := 0; i+2 < len(parts); i += 3 {
		add := string(parts[i])
		del := string(parts[i+1])
		path := string(parts[i+2])
		if path == "" {
			continue
		}
		if excludeRe.MatchString(path) {
			continue
		}
		// バイナリは numstat が '-' になる
		if add == "-" || del == "-" {
			continue
		}
		// Index上のblobサイズでフィルタ
		if sz, err := blobSizeInIndex(ctx, path); err == nil && sz > maxFileBytes {
			continue
		}
		patch, _ := runGit(ctx, "diff", "--cached", "--unified=0", "--no-color", "--", path)
		if len(patch) == 0 {
			continue
		}
		if len(patch) > perFileChars {
			patch = patch[:perFileChars]
		}
		if total+len(patch) > maxTotalBytes {
			break
		}
		b.WriteString("\n--- file: " + path + "\n")
		b.Write(patch)
		total += len(patch)
	}
	if total == 0 {
		return "", nil
	}
	return b.String(), nil
}

// ========== メイン ==========
func main() {
	// 引数: <msg_file> <commit_source> [<sha1>]
	if len(os.Args) < 2 {
		return
	}
	msgFile := os.Args[1]
	commitSource := ""
	if len(os.Args) >= 3 {
		commitSource = os.Args[2]
	}

	// -m 指定や既存メッセージがあれば尊重（上書きしたいならここを外す）
	if commitSource == "message" || hasNonCommentContent(msgFile) {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	prompt, err := collectPrompt(ctx)
	if err != nil || strings.TrimSpace(prompt) == "" {
		return
	}

	apiKey := os.Getenv("OPENAI_API_KEY")
	if apiKey == "" {
		return
	}
	client := openai.NewClient(option.WithAPIKey(apiKey))

	// 公式SDKの Chat Completions を利用（READMEのパターン） :contentReference[oaicite:1]{index=1}
	resp, err := client.Chat.Completions.New(ctx, openai.ChatCompletionNewParams{
		Model:    model,
		Messages: []openai.ChatCompletionMessageParamUnion{openai.SystemMessage("あなたは優れたGitコミットメッセージライターです。出力は1行のみ。コードフェンス禁止。"), openai.UserMessage(prompt)},
		// 温度などを詰めたい場合は openai.Float(0.2) のように指定できます
	})
	if err != nil || len(resp.Choices) == 0 {
		return
	}
	msg := strings.TrimSpace(resp.Choices[0].Message.Content)
	if i := strings.IndexByte(msg, '\n'); i >= 0 {
		msg = msg[:i]
	}
	if msg == "" {
		return
	}
	_ = os.WriteFile(msgFile, []byte(msg+"\n"), 0o644)
}
