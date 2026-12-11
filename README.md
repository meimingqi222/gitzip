# gitzip

按 `.gitignore` 规则打包文件夹为 ZIP 的命令行工具，压缩过程全程并行。纯 Go 标准库实现，无第三方依赖。

## 安装

```bash
go install github.com/meimingqi222/gitzip@latest   # 二进制进入 ~/go/bin（需在 PATH 中）
```

或从源码编译：

```bash
git clone https://github.com/meimingqi222/gitzip.git
cd gitzip
go build -o gitzip .
```

macOS 用户还可运行 `./install-finder.sh` 一并安装 Finder 右键操作（见下方「Finder 右键集成」）。

## 用法

```bash
go build -o gitzip .                 # 在本目录编译
./gitzip <文件夹>                     # 输出 <文件夹名>.zip 到文件夹的父目录
./gitzip .                           # 打包当前目录
./gitzip proj-a proj-b               # 多个目录各生成一个 ZIP
./gitzip proj -o /tmp/out.zip        # 指定输出（仅单目录时可用）
./gitzip proj --dry-run              # 只列出将打包的文件和大小
```

主要参数：`-j/-jobs N` 并行 worker 数（默认 CPU 核数）；`-level` 压缩等级（-1 默认，0–9）；`-store` 不压缩；`-exclude-seg` 追加排除的目录名（逗号分隔，可重复）；`-no-default-excludes` 不启用默认构建产物目录排除；`-no-prefix` ZIP 内不加顶层文件夹；`-v` 显示进度。

## 打包规则

- 输入目录下每个 Git 仓库（含有 `.git` 的目录）分别执行 `git ls-files -co --exclude-standard`，因此被追踪文件、未跟踪但未忽略的文件会包含，`.gitignore` 排除的文件不会包含，嵌套的 `.gitignore` 和否定规则（`!`）按 Git 语义生效。
- 不在任何仓库内的松散文件，按沿途各层 `.gitignore` 规则过滤（内置匹配实现，见 `ignore.go`）；被松散区域 `.gitignore` 忽略的目录整体跳过，包括其中嵌套的仓库。
- 在上述规则之外，默认还排除以下构建产物目录（与 `.gitignore` 无关，`-no-default-excludes` 可关）：`node_modules`、`target`、`dist`、`build`、`.venv`、`__pycache__`、`.cache`、`.next`、`.nuxt`、`.playwright-mcp`，以及所有 `.DS_Store`。
- 已被 Git 追踪的构建目录中文件（如误提交进 `dist/` 的内容）也会按上一条排除；空目录不写入 ZIP；符号链接按其指向内容打包，指向目录的符号链接和子模块 gitlink 条目会跳过并告警。
- 输出 ZIP 默认生成在输入目录的父目录，不会把自己打进包里。压缩以临时文件方式进行：全部文件先并行压缩到临时区，全部成功后才组装最终 ZIP，失败不会留下残缺文件；临时区占用约等于压缩后体积。

## 并行方式

三处使用 goroutine 并行：遍历目录时用信号量控制并发；对多个仓库的 `git ls-files` 用 worker pool 并行执行；压缩阶段每个 worker 独立读取一个文件、边压缩边算 CRC32 并写临时区，最后由单个 goroutine 用 `zip.CreateRaw` 顺序组装。内存占用与文件大小无关（大文件走临时文件，不进内存）。

## Finder 右键集成（macOS）

```bash
./install-finder.sh
```

该脚本编译二进制到 `~/.local/bin/gitzip`，并把 `finder/Gitzip.workflow` 安装到 `~/Library/Services/`，已包含在 PATH 中的话会同时在 `/opt/homebrew/bin` 建链接。之后在 Finder 中右键任意文件夹，选择「快速操作 → Gitzip 压缩」即可，ZIP 生成在该文件夹旁，通知栏会提示结果，详细日志在 `~/Library/Logs/gitzip.log`。菜单未出现时执行 `killall Finder` 重启访达。

卸载：

```bash
./uninstall-finder.sh
```

## 测试

```bash
go test ./...
```

覆盖 `.gitignore` 匹配语义（含锚定、否定、`**`）和一个含仓库 + 松散区域 + 中文文件名的端到端打包夹具。

## 许可证

MIT，见 [LICENSE](LICENSE)。
