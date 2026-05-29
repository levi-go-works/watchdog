# 看门狗程序 (Watchdog)

这是一个用Go语言实现的看门狗程序，可以监控多个应用程序并在它们异常退出时自动重启。

## 功能特性

- 通过TOML配置文件管理要监控的程序
- 支持同时监控多个程序
- 程序异常退出时，间隔1秒自动重启
- 支持自定义工作目录和启动参数
- 并发安全，支持优雅关闭
- 使用zap结构化日志记录
- 支持日志轮转（按大小和时间）

## 使用方法

### 1. 编译程序

```bash
go build -o watchdog.exe watchdog.go
```

### 2. 配置文件

编辑 `config.toml` 文件，添加要监控的程序：

```toml
[[programs]]
name = "web-server"
path = "C:\\path\\to\\your\\web-server.exe"
args = ["--port", "8080", "--config", "config.json"]
workdir = "C:\\path\\to\\your\\web-server"
auto_restart = true

[[programs]]
name = "database-service"
path = "C:\\path\\to\\your\\database-service.exe"
args = ["--connection-string", "localhost:5432"]
workdir = "C:\\path\\to\\your\\database-service"
auto_restart = true
```

### 3. 运行看门狗

```bash
watchdog.exe config.toml
```

## 配置文件说明

每个程序配置包含以下字段：

- `name`: 程序名称（唯一标识）
- `path`: 程序的完整路径
- `args`: 启动参数（可选）
- `workdir`: 工作目录（可选）
- `auto_restart`: 是否自动重启（true/false）

## 日志配置

程序使用zap日志库，支持通过TOML配置文件动态调整日志参数：

```toml
[log]
level = "info"              # 日志级别: debug, info, warn, error
max_size = 100              # 单个日志文件最大大小(MB)
max_backups = 3             # 保留的旧日志文件数量
max_age = 7                 # 日志文件保留天数
compress = true             # 是否压缩旧日志文件
console = true              # 是否输出到控制台
show_caller = true          # 是否显示调用者信息
show_stack = true           # 是否显示错误堆栈信息
```

### 配置参数说明

- **level**: 日志级别，可选值：`debug`, `info`, `warn`, `error`
- **max_size**: 单个日志文件最大大小（MB）
- **max_backups**: 保留的旧日志文件数量
- **max_age**: 日志文件保留天数
- **compress**: 是否压缩旧日志文件
- **console**: 是否同时输出到控制台
- **show_caller**: 是否在日志中显示调用者信息
- **show_stack**: 是否在错误日志中显示堆栈信息

### 日志文件

- **主日志文件**：`logs/watchdog.log`
- **错误日志文件**：`logs/watchdog-error.log`
- **轮转文件命名**：`watchdog-YYYY-MM-DDThh-mm-ss.log.gz`

日志格式为JSON，包含时间戳、日志级别、调用位置和结构化字段信息。

## 注意事项

- 确保程序路径正确且可执行
- 程序的输出会直接输出到控制台
- 按 Ctrl+C 可优雅关闭看门狗程序
- 日志会显示程序的启动、退出和重启信息
- 日志文件会自动轮转，旧文件会被压缩保存