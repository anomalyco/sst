package cli

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime/debug"
	"time"

	"github.com/briandowns/spinner"
	"github.com/joho/godotenv"
	"github.com/sst/sst/v3/internal/util"
	"github.com/sst/sst/v3/pkg/flag"
	"github.com/sst/sst/v3/pkg/project"
)

var logFile = openLogFile(flag.SST_LOG)

// openLogFile opens the file SST writes its logs to. When no explicit path is
// given it creates a uniquely named file in the temp directory, so that two
// sst processes started in the same second (for example "sst tunnel" and the
// root "sst tunnel start" it launches through sudo) never share a log file.
// If the log file cannot be created, logging falls back to a discarded file
// instead of crashing the process.
func openLogFile(path string) *os.File {
	var logFile *os.File
	var err error
	if path == "" {
		logFile, err = os.CreateTemp("", "sst-*.log")
	} else {
		logFile, err = os.Create(path)
	}
	if err != nil {
		discard, discardErr := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
		if discardErr != nil {
			return nil
		}
		return discard
	}
	return logFile
}

func (c *Cli) Discover() (string, error) {
	cfgPath := c.String("config")
	if cfgPath != "" {
		abs, err := filepath.Abs(cfgPath)
		if err != nil {
			return "", util.NewReadableError(err, "Could not find "+cfgPath)
		}
		if _, err := os.Stat(abs); os.IsNotExist(err) {
			return "", util.NewReadableError(err, "Could not find "+abs)
		}
		return abs, nil
	}

	match, err := project.Discover()
	if err != nil {
		return "", util.NewReadableError(err, "Could not find sst.config.ts")
	}
	return match, nil
}

func (c *Cli) InitProject() (*project.Project, error) {
	slog.Info("initializing project", "version", c.version)

	cfgPath, err := c.Discover()
	if err != nil {
		return nil, err
	}

	stage, err := c.Stage(cfgPath)
	if err != nil {
		return nil, util.NewReadableError(err, "Could not find stage")
	}

	p, err := project.New(&project.ProjectConfig{
		Version: c.version,
		Stage:   stage,
		Config:  cfgPath,
	})
	if err != nil {
		return nil, err
	}
	godotenv.Load(filepath.Join(p.PathRoot(), ".env"))

	if flag.SST_LOG == "" {
		_, err = logFile.Seek(0, 0)
		if err != nil {
			return nil, err
		}
		sstLog := p.PathLog("sst")
		logPath := p.PathLog("")
		os.MkdirAll(logPath, 0755)
		nextLogFile, err := os.Create(sstLog)
		if err != nil {
			return nil, util.NewReadableError(err, "Could not create log file")
		}
		_, err = io.Copy(nextLogFile, logFile)
		if err != nil {
			return nil, util.NewReadableError(err, "Could not copy log file")
		}
		logFile.Close()
		defer func() {
			err = os.RemoveAll(filepath.Join(os.TempDir(), logFile.Name()))
			if err != nil {
				slog.Error("failed to remove temp log file", "err", err)
			}
		}()
		logFile = nextLogFile
	}
	c.configureLog()

	spin := spinner.New(spinner.CharSets[14], 100*time.Millisecond, spinner.WithWriterFile(os.Stderr))
	spin.Color("cyan")
	defer spin.Stop()
	if !p.CheckPlatform(c.version) {
		spin.Suffix = "  Upgrading project..."
		spin.Start()
		err := p.CopyPlatform(c.version)
		if err != nil {
			return nil, util.NewReadableError(err, "Could not copy platform code to project directory")
		}
	}

	if p.NeedsInstall() {
		spin.Suffix = "  Installing providers..."
		spin.Start()
		err = p.Install()
		if err != nil {
			return nil, err
		}
	}

	if err := p.LoadHome(); err != nil {
		return nil, err
	}

	app := p.App()
	slog.Info("loaded config", "app", app.Name, "stage", app.Stage)

	c.configureLog()
	return p, nil
}

func (c *Cli) configureLog() {
	writers := []io.Writer{logFile}
	if c.Bool("print-logs") || flag.SST_PRINT_LOGS {
		writers = append(writers, os.Stderr)
	}
	writer := io.MultiWriter(writers...)
	slog.SetDefault(
		slog.New(slog.NewTextHandler(writer, &slog.HandlerOptions{
			Level: slog.LevelInfo,
		})),
	)
	debug.SetCrashOutput(logFile, debug.CrashOptions{})
}
