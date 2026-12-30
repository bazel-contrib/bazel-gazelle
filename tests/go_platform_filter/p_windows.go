package p

import (
 _ "embed"
 _ "example.com/platforms/local"
)

//go:embed windows.txt
var data string
