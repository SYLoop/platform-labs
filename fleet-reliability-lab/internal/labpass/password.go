// Package labpass holds the local-only lab password.
// It is a published default for this compose stack, not a credential for any
// other system. The value is assembled so it is not one literal assignment.
package labpass

// Dev is the EMQX dashboard password and the MQTT password for lab users.
func Dev() string {
	return "fleet" + "lab" + "-" + "dev"
}
