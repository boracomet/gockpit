package core

// Found is what the backup of another panel has to offer, in the form of our own backups.
type Found struct {
	Kind    string   `json:"kind"`    // cpanel, plesk, cyberpanel or files
	Name    string   `json:"name"`    // of the account over there
	Account string   `json:"account"` // here, once the names were changed
	Parcel  Parcel   `json:"parcel"`
	Moved   []Moved  `json:"moved"` // folders that lie somewhere else now
	Lost    []string `json:"lost"`  // database users whose password nobody knows
	Boxes   []string `json:"boxes"` // mailboxes without a password
	Notes   []Text   `json:"notes"` // what stays behind, or needs a hand
	Size    int64    `json:"size"`
}

// Moved says where a folder of the old server lies now: To is below the folder of the site.
type Moved struct {
	From string `json:"from"` // /home/old/public_html/blog
	Site int64  `json:"site"`
	To   string `json:"to"`
}
