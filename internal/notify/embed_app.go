//go:build notifyapp

package notify

import _ "embed"

//go:embed app/Switchboard.app.zip
var embedded []byte
