// Package brand is the only place that knows what the product is called. A new name is a change of this file.
package brand

const (
	Name = "Gockpit" // what people read
	Bin  = "gockpit" // the program, its system user and its folders
	Home = "https://github.com/boracomet/gockpit"
)

// Version is set by the build.
var Version = "0.1.1"

// Folders of the program on a server.
const (
	Etc     = "/etc/" + Bin
	Lib     = "/var/lib/" + Bin
	Run     = "/run/" + Bin
	Own     = "/run/" + Bin + "-panel" // the socket of the panel, for the command line
	Log     = "/var/log/" + Bin
	Opt     = "/opt/" + Bin
	Backups = "/var/backups/" + Bin
	Homes   = "/home"
)
