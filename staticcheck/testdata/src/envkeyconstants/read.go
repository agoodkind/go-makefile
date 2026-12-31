package envkeyconstants

import environment "os"

const (
	modeEnv          = "APP_MODE"
	duplicateModeEnv = "APP_MODE"
	correctEnv       = "APP_LOG"
)

func read(key string) {
	environment.Getenv("CROSS_FILE") // want `declare one package constant above functions for environment key "CROSS_FILE"`
	environment.LookupEnv(modeEnv)
	environment.Getenv(correctEnv)
	environment.Getenv(lateEnv)
	environment.Getenv("SINGLE_USE") // want `declare one package constant above functions for environment key "SINGLE_USE"`
	environment.Getenv(key)
	const localEnv = "LOCAL" // want `move localEnv above functions as a package constant for environment key "LOCAL"`
	environment.Getenv(localEnv)
	environment.LookupEnv(localEnv)
}

const lateEnv = "LATE" // want `move lateEnv above functions as a package constant for environment key "LATE"`
