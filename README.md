# Commit AI - AI自動コミットメッセージ生成ツール

Gitコミット時にAI（OpenAI GPT）が自動的にコミットメッセージを生成してくれるツールです。Conventional Commits形式の日本語コミットメッセージを生成します。

## 特徴

- 🤖 AI（OpenAI GPT）がコミットメッセージを自動生成
- 🇯🇵 日本語のConventional Commits形式に対応
- 🚀 gitのprepare-commit-msgフックとして動作
- 📁 ステージングされた差分を自動分析
- ⚡ 高速処理（20秒タイムアウト）
- 🛡️ バイナリファイルや不要ファイルを自動除外

## 必要要件

- Go 1.24.5以上
- OpenAI APIキー
- Gitリポジトリ

## インストール

### 1. ビルド

プロジェクトルートで以下のコマンドを実行してください。

**Linuxの場合:**
```bash
cd src
GOOS=linux GOARCH=amd64 go build -o prepare-commit-msg main.go
chmod +x prepare-commit-msg
mv prepare-commit-msg ../.git/hooks/
```

**macOS (Intel) の場合:**
```bash
cd src
GOOS=darwin GOARCH=amd64 go build -o prepare-commit-msg main.go
chmod +x prepare-commit-msg
mv prepare-commit-msg ../.git/hooks/
```

**macOS (Apple Silicon) の場合:**
```bash
cd src
GOOS=darwin GOARCH=arm64 go build -o prepare-commit-msg main.go
chmod +x prepare-commit-msg
mv prepare-commit-msg ../.git/hooks/
```

**Windowsの場合:**
```cmd
cd src
GOOS=windows GOARCH=amd64 go build -o prepare-commit-msg.exe main.go
move prepare-commit-msg.exe ..\hooks\
```

### 2. OpenAI APIキーの設定

環境変数にOpenAI APIキーを設定してください：

```bash
export OPENAI_API_KEY="your-api-key-here"
```

または、`.bashrc` や `.zshrc` に以下を追加：

```bash
echo 'export OPENAI_API_KEY="your-api-key-here"' >> ~/.bashrc
source ~/.bashrc
```

## 使い方

### 基本的な使い方

1. ファイルをステージング：
```bash
git add <ファイル名>
```

2. コミット（メッセージは自動生成されます）：
```bash
git commit
```

コミット時に自動的にAIが差分を分析し、適切なコミットメッセージを生成します。

### 例

```bash
# ファイルを追加
git add src/main.go

# コミット実行（AIが自動的にメッセージ生成）
git commit
```

### 手動テスト

Gitフックをインストールせずに手動でテストするには：

```bash
# まずファイルをステージング
git add <ファイル名>

# 手動テスト実行（標準出力にコミットメッセージが出力）
./prepare-commit-msg stdout
```

### デバッグテスト

デバッグログ付きでテストするには：

```bash
# デバッグモードで手動テスト
COMMIT_AI_DEBUG=1 ./prepare-commit-msg stdout
```

生成されるメッセージ例：
- `feat: 新機能の追加`
- `fix: バグ修正`
- `docs: ドキュメント更新`
- `refactor: コードリファクタリング`

## 設定

### カスタマイズ可能な設定（main.go内の定数）

```go
const (
    model         = openai.ChatModelGPT5Nano // 使用するGPTモデル
    maxFileBytes  = int64(100_000)           // 1ファイルのサイズ上限
    maxTotalBytes = 50_000                   // プロンプト総量上限
    perFileChars  = 2000                     // 各ファイルのパッチ文字数上限
)
```

### 除外ファイル設定

以下の正規表現で除外されるファイル：
```go
var excludeRe = regexp.MustCompile(`(^|/)(dist|build|vendor|node_modules)/|\.lock$|\.min\.[^/]+$|\.map$`)
```

## 注意事項

### 既存メッセージの尊重
- `-m` オプションでメッセージを指定した場合、AI生成をスキップします
- コミットメッセージファイルに既に内容がある場合もスキップします

### 制限事項
- ステージングされた差分がない場合は動作しません
- OpenAI APIキーが設定されていない場合は動作しません
- 大きなファイル（100KB以上）は除外されます
- タイムアウトは20秒です

### セキュリティ
- OpenAI APIキーは環境変数で管理することを推奨します
- コードの内容がOpenAIのサーバーに送信されます

## アンインストール

Gitフックを削除するだけです：

```bash
rm .git/hooks/prepare-commit-msg
```

## デバッグ

デバッグログを出力するには、環境変数 `COMMIT_AI_DEBUG=1` を設定してください：

```bash
export COMMIT_AI_DEBUG=1
git commit
```

デバッグログには以下の情報が含まれます：
- プログラムの起動と引数情報
- ステージングされたファイルの処理状況
- API呼び出しの詳細
- エラーの原因特定

### よくあるデバッグメッセージ

- `SKIP: No staged changes found` - ステージングされたファイルがない
- `ERROR: OPENAI_API_KEY environment variable is not set` - APIキーが設定されていない
- `Excluding file (matches exclude pattern)` - 除外パターンマッチ（ビルドファイル、依存関係など）
- `ERROR: OpenAI API call failed` - API呼び出しエラー

### 除外されるファイルパターン

以下のファイル/ディレクトリは自動的に除外されます：

**ビルド/出力ディレクトリ:**
- `dist/`, `build/`, `out/`, `target/`

**依存関係:**
- `node_modules/`, `vendor/`, `__pycache__/`, `.nuget/`

**バージョン管理:**
- `.git/`, `.svn/`, `.hg/`

**IDE/エディタ:**
- `.vscode/`, `.idea/`, `.vs/`, `.settings/`

**ファイルタイプ:**
- ログファイル: `*.log`, `npm-debug.log*`
- ロックファイル: `*.lock`, `package-lock.json`
- バイナリ: `*.exe`, `*.dll`, `*.so`
- 圧縮ファイル: `*.zip`, `*.tar.gz`

## トラブルシューティング

### コミットメッセージが生成されない場合
1. OpenAI APIキーが正しく設定されているか確認
2. ステージングされたファイルがあるか確認（`git status`）
3. 除外ファイルパターンに該当していないか確認
4. デバッグモードで実行してログを確認

### gituiなどのGUIツールで動作しない場合
Git GUIツール（gitui, GitKrakenなど）は `-m` オプション付きでコミットを実行することがあります。この場合、コミットソースが "message" となり、AI生成がスキップされます。

**解決策:**
1. **コマンドライン使用**: `git commit` （-mオプションなし）
2. **環境変数設定**: `COMMIT_AI_FORCE=1 git commit` （強制的にAI生成を実行）
3. **手動テスト**: `./prepare-commit-msg stdout` でコミットメッセージを確認

### Gitフックが実行されない場合
1. `.git/hooks/prepare-commit-msg` の実行権限を確認
2. Gitフックファイルが正しい場所にあるか確認
3. `git config core.hooksPath` が設定されていないか確認

### エラーが発生する場合
- ネットワーク接続を確認
- OpenAI APIの利用制限を確認
- Goのバージョンが1.24.5以上であることを確認
- デバッグログでエラーの詳細を確認

## ライセンス

このプロジェクトはMITライセンスの下で公開されています。
