#ビルドして、gitのhook登録

# Linux
GOOS=linux   GOARCH=amd64 go build -o prepare-commit-msg main.go && chmod +x prepare-commit-msg 
mv prepare-commit-msg <TARGET_PROJECT_PATH>/.git/hooks/

# macOS (Apple Silicon)
GOOS=darwin  GOARCH=arm64 go build -o prepare-commit-msg main.go && chmod +x prepare-commit-msg
mv prepare-commit-msg <TARGET_PROJECT_PATH>/.git/hooks/

# Windows
GOOS=windows GOARCH=amd64 go build -o prepare-commit-msg.exe main.go
move prepare-commit-msg.exe <TARGET_PROJECT_PATH>\.git\hooks\
