package main

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"sync"
	"time"

	"github.com/BurntSushi/toml"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"gopkg.in/natefinch/lumberjack.v2"
)

type Program struct {
	Name        string   `toml:"name"`
	Path        string   `toml:"path"`
	Args        []string `toml:"args"`
	WorkDir     string   `toml:"workdir"`
	AutoRestart bool     `toml:"auto_restart"`
}

type LogConfig struct {
	Level      string `toml:"level"`       // debug, info, warn, error
	MaxSize    int    `toml:"max_size"`    // megabytes
	MaxBackups int    `toml:"max_backups"` // number of old files
	MaxAge     int    `toml:"max_age"`     // days
	Compress   bool   `toml:"compress"`    // compress old files
	Console    bool   `toml:"console"`     // output to console
	ShowCaller bool   `toml:"show_caller"` // show caller info
	ShowStack  bool   `toml:"show_stack"`  // show stacktrace for errors
}

type Config struct {
	Programs []Program `toml:"programs"`
	Log      LogConfig `toml:"log"`
}

type Watcher struct {
	config    Config
	processes map[string]*exec.Cmd
	running   map[string]bool
	mutex     sync.RWMutex
	stopChans map[string]chan bool
	logger    *zap.Logger
}

func initLogger(logConfig LogConfig) (*zap.Logger, error) {
	if err := os.MkdirAll("logs", 0755); err != nil {
		return nil, fmt.Errorf("failed to create logs directory: %v", err)
	}

	// Parse log level
	level, err := zapcore.ParseLevel(logConfig.Level)
	if err != nil {
		return nil, fmt.Errorf("invalid log level '%s': %v", logConfig.Level, err)
	}

	// Configure log rotation with lumberjack
	writeSyncer := zapcore.AddSync(&lumberjack.Logger{
		Filename:   "logs/watchdog.log",
		MaxSize:    logConfig.MaxSize,
		MaxBackups: logConfig.MaxBackups,
		MaxAge:     logConfig.MaxAge,
		Compress:   logConfig.Compress,
	})

	errorWriteSyncer := zapcore.AddSync(&lumberjack.Logger{
		Filename:   "logs/watchdog-error.log",
		MaxSize:    logConfig.MaxSize,
		MaxBackups: logConfig.MaxBackups,
		MaxAge:     logConfig.MaxAge,
		Compress:   logConfig.Compress,
	})

	// Custom encoder config
	encoderConfig := zapcore.EncoderConfig{
		TimeKey:        "timestamp",
		LevelKey:       "level",
		NameKey:        "logger",
		CallerKey:      "caller",
		MessageKey:     "message",
		StacktraceKey:  "stacktrace",
		LineEnding:     zapcore.DefaultLineEnding,
		EncodeLevel:    zapcore.LowercaseLevelEncoder,
		EncodeTime:     zapcore.ISO8601TimeEncoder,
		EncodeDuration: zapcore.SecondsDurationEncoder,
		EncodeCaller:   zapcore.ShortCallerEncoder,
	}

	// Create cores
	var cores []zapcore.Core

	// File output for all levels
	cores = append(cores, zapcore.NewCore(zapcore.NewJSONEncoder(encoderConfig), writeSyncer, level))

	// Error file output
	cores = append(cores, zapcore.NewCore(zapcore.NewJSONEncoder(encoderConfig), errorWriteSyncer, zapcore.ErrorLevel))

	// Console output if enabled
	if logConfig.Console {
		cores = append(cores, zapcore.NewCore(zapcore.NewJSONEncoder(encoderConfig), zapcore.AddSync(os.Stdout), level))
		cores = append(cores, zapcore.NewCore(zapcore.NewJSONEncoder(encoderConfig), zapcore.AddSync(os.Stderr), zapcore.ErrorLevel))
	}

	// Create logger with options
	var options []zap.Option
	if logConfig.ShowCaller {
		options = append(options, zap.AddCaller())
	}
	if logConfig.ShowStack {
		options = append(options, zap.AddStacktrace(zapcore.ErrorLevel))
	}

	return zap.New(zapcore.NewTee(cores...), options...), nil
}

func NewWatcher(configFile string) (*Watcher, error) {
	var config Config
	if _, err := toml.DecodeFile(configFile, &config); err != nil {
		return nil, fmt.Errorf("failed to parse config file: %v", err)
	}

	// Set default log values if not provided
	if config.Log.Level == "" {
		config.Log.Level = "info"
	}
	if config.Log.MaxSize == 0 {
		config.Log.MaxSize = 100
	}
	if config.Log.MaxBackups == 0 {
		config.Log.MaxBackups = 3
	}
	if config.Log.MaxAge == 0 {
		config.Log.MaxAge = 7
	}
	if config.Log.Console == false {
		config.Log.Console = true
	}
	if config.Log.ShowCaller == false {
		config.Log.ShowCaller = true
	}
	if config.Log.ShowStack == false {
		config.Log.ShowStack = true
	}

	logger, err := initLogger(config.Log)
	if err != nil {
		return nil, fmt.Errorf("failed to initialize logger: %v", err)
	}

	return &Watcher{
		config:    config,
		processes: make(map[string]*exec.Cmd),
		running:   make(map[string]bool),
		stopChans: make(map[string]chan bool),
		logger:    logger,
	}, nil
}

func (w *Watcher) StartProgram(program Program) error {
	w.mutex.Lock()
	defer w.mutex.Unlock()

	if w.running[program.Name] {
		return fmt.Errorf("program %s is already running", program.Name)
	}

	cmd := exec.Command(program.Path, program.Args...)

	if program.WorkDir != "" {
		cmd.Dir = program.WorkDir
	}

	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("failed to start program %s: %v", program.Name, err)
	}

	w.processes[program.Name] = cmd
	w.running[program.Name] = true
	w.stopChans[program.Name] = make(chan bool)

	w.logger.Info("Started program",
		zap.String("program", program.Name),
		zap.Int("pid", cmd.Process.Pid),
	)

	go w.monitorProgram(program, cmd)

	return nil
}

func (w *Watcher) monitorProgram(program Program, cmd *exec.Cmd) {
	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
	}()

	select {
	case err := <-done:
		w.mutex.Lock()
		w.running[program.Name] = false
		delete(w.processes, program.Name)
		w.mutex.Unlock()

		if err != nil {
			w.logger.Error("Program exited with error",
				zap.String("program", program.Name),
				zap.Error(err),
			)
		} else {
			w.logger.Info("Program exited normally",
				zap.String("program", program.Name),
			)
		}

		if program.AutoRestart {
			w.logger.Info("Restarting program in 1 second",
				zap.String("program", program.Name),
			)
			time.Sleep(1 * time.Second)
			go w.StartProgram(program)
		}

	case <-w.stopChans[program.Name]:
		w.logger.Info("Stopping program",
			zap.String("program", program.Name),
		)
		if cmd.Process != nil {
			cmd.Process.Kill()
		}
		w.mutex.Lock()
		w.running[program.Name] = false
		delete(w.processes, program.Name)
		delete(w.stopChans, program.Name)
		w.mutex.Unlock()
	}
}

func (w *Watcher) StopProgram(name string) error {
	w.mutex.Lock()
	defer w.mutex.Unlock()

	if !w.running[name] {
		return fmt.Errorf("program %s is not running", name)
	}

	close(w.stopChans[name])
	return nil
}

func (w *Watcher) StartAll() error {
	for _, program := range w.config.Programs {
		if err := w.StartProgram(program); err != nil {
			w.logger.Error("Failed to start program",
				zap.String("program", program.Name),
				zap.Error(err),
			)
		}
	}
	return nil
}

func (w *Watcher) StopAll() {
	w.mutex.Lock()
	defer w.mutex.Unlock()

	for name := range w.running {
		if stopChan, exists := w.stopChans[name]; exists {
			close(stopChan)
		}
	}
}

func main() {
	if len(os.Args) < 2 {
		log.Fatal("Usage: watchdog <config-file>")
	}

	configFile := os.Args[1]

	watcher, err := NewWatcher(configFile)
	if err != nil {
		log.Fatal(err)
	}

	if err := watcher.StartAll(); err != nil {
		log.Fatal(err)
	}

	c := make(chan os.Signal, 1)
	signal.Notify(c, os.Interrupt)
	<-c

	watcher.StopAll()
	watcher.logger.Info("Watchdog stopped")
	watcher.logger.Sync()
}
