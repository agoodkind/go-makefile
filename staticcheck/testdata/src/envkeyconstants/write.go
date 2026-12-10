package envkeyconstants

import (
	"os"
	"syscall"

	"envkeyconstants/shared"
)

func write() {
	os.Setenv("CROSS_"+"FILE", "SINGLE_USE") // want `declare one package constant above functions for environment key "CROSS_FILE"`
	os.Unsetenv("APP_MODE")                  // want `reuse modeEnv for environment key "APP_MODE"`
	os.Getenv(duplicateModeEnv)              // want `reuse modeEnv for environment key "APP_MODE"`
	os.Setenv(correctEnv, "debug")
	syscall.Getenv(lateEnv)
	os.LookupEnv(shared.ReusedEnv)
	os.Getenv("IMPORTED_KEY") // want `reuse ReusedEnv for environment key "IMPORTED_KEY"`
	var os struct{ Getenv func(string) string }
	os.Getenv("SINGLE_USE")
}
