package pluginapps

// Only builds with the unofficial TIDAL service know the permission.
func init() {
	allowedPermissions["tidal"] = true
	integrationPoints["tidal"] = "provider"
}
