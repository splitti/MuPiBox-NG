package server

import "sync"

// Serialize consent mutations and private runtime actions. The public stub
// never calls the privileged installer.
var tidalRuntimeSettingsMu sync.Mutex
