// Package beta defines the isolated, simulated wallet used for invitation testing.
package beta

const (
	Environment   = "beta"
	Database      = "dexwallet_beta"
	MySQLAddress  = "wallet-db:3306"
	AppUser       = "wallet_app"
	MigrationUser = "wallet_migrate"
	SigningPrefix = "beta_"
)

func AllowsSimulation(environment, mode string) bool {
	return environment == "local" && mode == "dev" || environment == Environment && mode == "pro"
}
