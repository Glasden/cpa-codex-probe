package plugin

import (
	_ "embed"
	"encoding/base64"
)

//go:embed web/ui.html
var uiHTML []byte

var pluginLogo = "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(pluginIconSVG))

const pluginIconSVG = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="#72787c" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
  <style>@media (prefers-color-scheme: dark) { svg { stroke: #9c9d9b; } }</style>
  <circle cx="12" cy="12" r="9"/>
  <circle cx="12" cy="12" r="4.5"/>
  <path d="M12 3v3"/>
  <path d="M12 18v3"/>
  <path d="M3 12h3"/>
  <path d="M18 12h3"/>
  <circle cx="12" cy="12" r="1.4" fill="#72787c"/>
</svg>`
