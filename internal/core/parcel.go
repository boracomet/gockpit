package core

// Parcel is what the panel knows about one account. It travels with every backup, so that the account can come back on
// a server that has never heard of it. What only the engine knows, such as keys, lies beside it.
type Parcel struct {
	Format    int          `json:"format"`
	Version   string       `json:"version"` // of the panel that wrote it
	Made      int64        `json:"made"`
	Account   string       `json:"account"`
	IPs       []string     `json:"ips"` // of the server at that time; DNS records with them move along
	Owner     ParcelOwner  `json:"owner"`
	Sites     []ParcelSite `json:"sites"`
	Databases []ParcelDB   `json:"databases"`
	Jobs      []Job        `json:"jobs"`
	Zones     []Zone       `json:"zones"`
	Mail      []ParcelMail `json:"mail"`
	FTP       []FTPUser    `json:"ftp"`
	Keys      []ParcelKey  `json:"keys"`
}

// ParcelFormat is the number of the format this version writes. It reads this one and all before it.
const ParcelFormat = 1

type ParcelOwner struct {
	Email   string `json:"email"`
	Name    string `json:"name"`
	Locale  string `json:"locale"`
	Plan    string `json:"plan,omitempty"`
	Limits  Limits `json:"limits"`
	Extra   Limits `json:"extra,omitzero"`    // what of it does not come from the package
	Shell   string `json:"shell,omitempty"`   // on or off, when it is not as the package says
	Private string `json:"private,omitempty"` // role, password and notes; only the panel that wrote it can read them
}

type ParcelSite struct {
	Site
	Hook   string       `json:"hook,omitempty"`
	Commit string       `json:"commit,omitempty"`
	Backup bool         `json:"backup"`
	Files  bool         `json:"files"` // false: its owner leaves it out of the backups, only the settings are here
	Watch  *ParcelWatch `json:"watch,omitempty"`
	Login  string       `json:"login,omitempty"` // the password for the registry of a container, only for this panel
}

// ParcelWatch is how the panel looks whether a site is up.
type ParcelWatch struct {
	Every int    `json:"every"`
	Path  string `json:"path"`
	Word  string `json:"word,omitempty"`
	Slow  int    `json:"slow"`
}

type ParcelDB struct {
	Engine string   `json:"engine"`
	Name   string   `json:"name"`
	User   string   `json:"user"`
	Site   int64    `json:"site,omitempty"`
	Users  []DBUser `json:"users,omitempty"` // besides User
}

// DBUser is one more user of a database, with a password of its own.
type DBUser struct {
	Name string `json:"name"`
	Read bool   `json:"read"` // it may look, but not change anything
}

// File is the name of its dump beside the parcel.
func (d ParcelDB) File() string { return d.Engine + "-" + d.Name + ".sql" }

type ParcelMail struct {
	Domain  string      `json:"domain"`
	Boxes   []Mailbox   `json:"boxes"`
	Aliases []MailAlias `json:"aliases"`
	// Backups of older versions and imports do not say anything about it, and nothing about the rules of the mailboxes.
	Settings *ParcelMailSettings `json:"settings,omitempty"`
}

// ParcelMailSettings are those of a mail domain. The password for another mail server is sealed: only the panel that wrote
// it can read it.
type ParcelMailSettings struct {
	Spam  SpamRules  `json:"spam,omitzero"`
	Ways  MailWays   `json:"ways,omitzero"`
	Lists []MailList `json:"lists,omitempty"`
}

type ParcelKey struct {
	Name string `json:"name"`
	Key  string `json:"key"`
}
