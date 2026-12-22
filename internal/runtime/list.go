package runtime

import "fennec/internal/toolpath"

// Compatibility entrypoint; the daemon uses LocalRuntime.List on its resident channel.
const ListScript = "exec " + toolpath.RemoteServer + " list\n"
