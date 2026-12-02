package cmd

import (
	"bytes"
	"strings"
	"testing"
)

// executeCommand runs the root command with the given arguments and returns
// the error and the output cobra itself writes (usage, help, version).
func executeCommand(t *testing.T, args ...string) (string, error) {
	t.Helper()
	buf := new(bytes.Buffer)
	rootCmd.SetOut(buf)
	rootCmd.SetErr(buf)
	rootCmd.SetArgs(args)
	t.Cleanup(func() {
		rootCmd.SetOut(nil)
		rootCmd.SetErr(nil)
		rootCmd.SetArgs(nil)
	})
	err := rootCmd.Execute()
	return buf.String(), err
}

func setCredentials(t *testing.T) {
	t.Helper()
	t.Setenv("SWITCHBOT_TOKEN", "dummy-token")
	t.Setenv("SWITCHBOT_CLIENT_SECRET", "dummy-secret")
}

func assertErrorContains(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error containing %q, got nil", want)
	}
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("expected error containing %q, got %q", want, err.Error())
	}
}

func TestCommandsRequireCredentials(t *testing.T) {
	commands := [][]string{
		{"list"},
		{"describe", "D1"},
		{"on", "D1"},
		{"off", "D1"},
		{"run-customize", "D1", "button"},
		{"ac", "on", "D1", "--temperature", "25"},
		{"ac", "off", "D1"},
		{"bulb", "set", "brightness", "D1", "50"},
		{"bulb", "set", "colortemperature", "D1", "4000"},
		{"tv", "channel-up", "D1"},
		{"tv", "channel-down", "D1"},
		{"tv", "volume-up", "D1"},
		{"tv", "volume-down", "D1"},
		{"tv", "set-channel", "D1", "3"},
		{"scene", "list"},
		{"scene", "run", "S1"},
		{"webhook", "create", "https://example.com/hook"},
		{"webhook", "delete", "https://example.com/hook"},
		{"webhook", "get"},
		{"webhook", "update", "https://example.com/hook"},
	}

	for _, args := range commands {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			t.Setenv("SWITCHBOT_TOKEN", "")
			t.Setenv("SWITCHBOT_CLIENT_SECRET", "")
			_, err := executeCommand(t, args...)
			assertErrorContains(t, err, "SWITCHBOT_TOKEN and SWITCHBOT_CLIENT_SECRET must be set")
		})
	}
}

func TestCommandsRequireBothCredentials(t *testing.T) {
	t.Run("token only", func(t *testing.T) {
		t.Setenv("SWITCHBOT_TOKEN", "dummy-token")
		t.Setenv("SWITCHBOT_CLIENT_SECRET", "")
		_, err := executeCommand(t, "list")
		assertErrorContains(t, err, "must be set")
	})
	t.Run("secret only", func(t *testing.T) {
		t.Setenv("SWITCHBOT_TOKEN", "")
		t.Setenv("SWITCHBOT_CLIENT_SECRET", "dummy-secret")
		_, err := executeCommand(t, "list")
		assertErrorContains(t, err, "must be set")
	})
}

func TestArgumentCountValidation(t *testing.T) {
	setCredentials(t)
	commands := [][]string{
		{"describe"},
		{"describe", "D1", "extra"},
		{"bulb", "set", "brightness", "D1"},
		{"tv", "set-channel", "D1"},
		{"scene", "run"},
		{"ac", "on", "--temperature", "25"},
	}
	for _, args := range commands {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			_, err := executeCommand(t, args...)
			assertErrorContains(t, err, "arg(s)")
		})
	}
}

func TestBulbSetBrightnessValidation(t *testing.T) {
	setCredentials(t)
	tests := []struct {
		level string
		want  string
	}{
		{"abc", "invalid brightness level: abc"},
		{"0", "brightness level must be between 1 and 100, got 0"},
		{"101", "brightness level must be between 1 and 100, got 101"},
		{"-5", "brightness level must be between 1 and 100, got -5"},
	}
	for _, tt := range tests {
		t.Run(tt.level, func(t *testing.T) {
			_, err := executeCommand(t, "bulb", "set", "brightness", "D1", "--", tt.level)
			assertErrorContains(t, err, tt.want)
		})
	}
}

func TestAcOnValidation(t *testing.T) {
	setCredentials(t)

	t.Run("temperature is required", func(t *testing.T) {
		// Reset flag state possibly left over from other tests.
		if err := acOnCmd.Flags().Set("temperature", "0"); err != nil {
			t.Fatal(err)
		}
		acOnCmd.Flags().Lookup("temperature").Changed = false
		_, err := executeCommand(t, "ac", "on", "D1")
		assertErrorContains(t, err, `required flag(s) "temperature" not set`)
	})

	t.Run("invalid mode", func(t *testing.T) {
		_, err := executeCommand(t, "ac", "on", "D1", "-t", "25", "--mode", "turbo", "--fan-speed", "auto")
		assertErrorContains(t, err, "invalid mode: turbo")
	})

	t.Run("invalid fan speed", func(t *testing.T) {
		_, err := executeCommand(t, "ac", "on", "D1", "-t", "25", "--mode", "cool", "--fan-speed", "max")
		assertErrorContains(t, err, "invalid fan speed: max")
	})
}

func TestUnknownCommand(t *testing.T) {
	_, err := executeCommand(t, "no-such-command")
	assertErrorContains(t, err, `unknown command "no-such-command"`)
}

func TestSubcommandsRegistered(t *testing.T) {
	want := map[string][]string{
		"":        {"ac", "bulb", "describe", "list", "off", "on", "run-customize", "scene", "tv", "version", "webhook"},
		"ac":      {"off", "on"},
		"bulb":    {"set"},
		"scene":   {"list", "run"},
		"tv":      {"channel-down", "channel-up", "set-channel", "volume-down", "volume-up"},
		"webhook": {"create", "delete", "get", "update"},
	}
	for parent, children := range want {
		cmd := rootCmd
		if parent != "" {
			found, _, err := rootCmd.Find([]string{parent})
			if err != nil {
				t.Fatalf("command %q not found: %v", parent, err)
			}
			cmd = found
		}
		for _, child := range children {
			if found, _, err := cmd.Find([]string{child}); err != nil || found == cmd {
				t.Errorf("subcommand %q of %q not registered", child, parent)
			}
		}
	}
}
