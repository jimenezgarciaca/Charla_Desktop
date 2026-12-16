// Package appinfo reúne el nombre y la versión de la aplicación.
package appinfo

import "regexp"

// Name es el nombre visible de la aplicación.
const Name = "Charla Desktop"

// Version se fija al compilar con
// -ldflags "-X github.com/jimenezgarciaca/Charla_Desktop/internal/appinfo.Version=X.Y.Z".
var Version = "dev"

// Commit es el commit compilado, fijado igual que Version.
var Commit = ""

var semver = regexp.MustCompile(`^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)$`)

// IsRelease indica si la versión es una versión semántica publicable.
func IsRelease(v string) bool {
	return semver.MatchString(v)
}

// Display devuelve el texto de versión que se muestra en la interfaz.
func Display() string {
	if Commit == "" {
		return Name + " " + Version
	}
	short := Commit
	if len(short) > 7 {
		short = short[:7]
	}
	return Name + " " + Version + " (" + short + ")"
}
