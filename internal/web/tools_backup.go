package web

import (
	"encoding/json"

	"github.com/boracomet/gockpit/internal/panel"
)

var (
	argVault  = arg{name: "vault", kind: "number", about: "The number of the vault from list_backups", need: true}
	argDepot  = arg{name: "place", kind: "number", about: "The number of the place where the backup lies, from list_backups", need: true}
	argSnap   = arg{name: "backup", kind: "text", about: "The id of the backup from list_backups", to: "snap", need: true}
	argNumber = arg{name: "place", kind: "number", about: "Its number from list_backup_places", to: "id", need: true}
	argWhen   = text("when", "The times as five fields: minute, hour, day, month, weekday. \"0 3 * * *\" is every night at three, \"30 2 * * 1\" Mondays at half past two. \"never\" for no backups by themselves")
)

// placeArgs are the fields of a place. What is secret goes in here and never comes out again.
func placeArgs(own ...arg) []arg {
	return append(own, text("name", "What you want to call it"),
		text("endpoint", "The address of s3 and webdav, https://…"), text("region", "The region of s3"), text("bucket", "The bucket of s3 and google, the container of azure"),
		text("host", "The server of sftp, with its port when it is not 22"), text("path", "A folder there"),
		text("user", "The login of sftp and webdav, the access key of s3, the storage account of azure"), text("password", "The password of sftp and webdav, the secret key of s3, the key of azure. No answer ever shows it"),
		text("key", "The private SSH key of sftp instead of a password, or the key file of google, as text. No answer ever shows it"),
		text("when", "When backups go there: empty with the other backups of the account, \"never\" only by hand, or times as in plan_backups"), num("keep", "How many to keep there, 0 for as many as of the other backups"), yes("off", "Send nothing new there"),
		arg{name: "shared", kind: "text", about: "Whose backups may go there too: none, all accounts below you, or some of them", staff: true, of: []string{"none", "all", "some"}}, arg{name: "with", kind: "numbers", about: "These accounts when shared is some, by their numbers", staff: true})
}

func init() {
	tools = append(tools,
		tool{name: "list_backups", about: "The backups of an account: where each lies, when it was made and what it holds, the plan, and copies that failed. \"site\" in a backup means that it holds only this website.", method: look, path: "/backups", args: []arg{argFiles}, shape: shortBackups},
		tool{name: "show_backup", about: "What a backup holds: websites, databases, mailboxes, DNS zones. With a path it lists that folder of the files.", method: look, path: "/backups/of/{vault}/{place}/{snap}", args: []arg{argVault, argDepot, argSnap, text("path", "A folder in the files of the account, sites/shop.com")}},
		tool{name: "make_backup", about: "Makes a backup now: of one website with its databases, or of the whole account with databases, mail and DNS when no website is named.", method: act, path: "/backups", args: []arg{
			{name: "site", kind: "site", about: "The domain of the website. Leave it out for the whole account"}, argFor}},
		tool{name: "restore_backup", about: "Brings back what you name from a backup. What is there now is overwritten.", method: act, path: "/backups/of/{vault}/{place}/{snap}/restore", danger: true, args: []arg{argVault, argDepot, argSnap,
			yes("all", "Everything the backup holds"), {name: "sites", kind: "numbers", about: "These websites, by their numbers in show_backup"}, yes("settings", "Of these websites the settings and scheduled jobs"), yes("content", "Of these websites the files"),
			list("databases", "These databases by name. \"site\" stands for all of the websites named"), list("boxes", "These mailboxes by address"), list("zones", "The DNS records of these domains"), list("files", "Single files and folders, sites/shop.com/public/index.php")}},
		tool{name: "remove_backup", about: "Deletes a backup.", method: act, path: "/backups/of/{vault}/{place}/{snap}/remove", danger: true, args: []arg{argVault, argDepot, argSnap}},
		tool{name: "plan_backups", about: "When backups of an account are made by themselves, and how many are kept.", method: act, path: "/backups/plan", args: []arg{argWhen, num("keep", "How many to keep"), yes("standard", "Follow the times of the provider"), argFor}},
		tool{name: "list_backup_places", about: "Where backups can go: your own places and those you may use. Passwords and keys are never shown.", method: look, path: "/backups/places", shape: shortPlaces},
		tool{name: "add_backup_place", about: "Adds a storage for backups and tries it with a small one: s3 and everything that speaks it (Backblaze B2, Cloudflare R2, Wasabi, MinIO), sftp, webdav, azure, google. Backups are encrypted before they leave the server.", method: act, path: "/backups/places",
			args: placeArgs(one("kind", "local is a folder where a disk is mounted, for administrators only", "s3", "sftp", "webdav", "azure", "google", "local").must())},
		tool{name: "change_backup_place", about: "Changes a storage for backups. Only the fields you send change. With another address the password or key has to be sent again.", method: act, path: "/backups/places/{id}", danger: true, args: placeArgs(argNumber)},
		tool{name: "test_backup_place", about: "Sends a small backup to a storage and back.", method: act, path: "/backups/places/{id}/test", args: []arg{argNumber}},
		tool{name: "remove_backup_place", about: "Takes a storage out of the panel. What lies there stays there.", method: act, path: "/backups/places/{id}/remove", danger: true, args: []arg{argNumber}},
		tool{name: "show_import", about: "What was found in the archive or on the server of another panel, what is missing for it, and how far the import is. It says too what cannot be taken over.", method: look, path: "/import", args: []arg{argFiles}, shape: importState},
		tool{name: "fetch_import", about: "Copies a website from another server by sftp or ftp, or reads an archive of cPanel (cpmove-*.tar.gz, backup-*.tar.gz), Plesk or CyberPanel that lies on this server. Nothing is changed yet, show_import tells what was found. A person uploads an archive or an SQL file at /import.", method: act, path: "/import/fetch", args: []arg{
			one("kind", "file is an archive on this server, for administrators only. The others copy one website", "sftp", "ftps", "ftp", "file").must(), need("path", "The folder of the website there, or the archive here"), text("domain", "The domain of the website. Not needed for an archive that says it itself"),
			text("host", "The other server, with its port when it is not the usual one"), text("login", "The login there"), text("password", "The password there. It is not kept"), text("key", "A private SSH key instead of the password, as text. It is not kept"), argFor}},
		tool{name: "start_import", about: "Takes over what show_import found, all of it or only what you name. A website, mailbox or domain of the same name in this account is replaced.", method: act, path: "/import/start", danger: true, args: []arg{argFor,
			yes("all", "Everything that was found"), {name: "sites", kind: "numbers", about: "These websites, by their numbers in show_import"},
			list("databases", "These databases by name. \"site\" stands for all of the websites named"), list("boxes", "These mailboxes by address"), list("zones", "The DNS records of these domains")}},
		tool{name: "give_import", about: "Hands what you read into your own account to a customer: to one you have, or to a new one that is made for it. After that start_import with this account takes it over. Without \"invite\" the answer holds the password of a new customer.", role: panel.Reseller, method: act, path: "/import/give", args: []arg{
			{name: "account", kind: "person", about: "E-mail address of the customer who gets it. Leave it out for a new one", to: "to", staff: true}, text("email", "E-mail address of the new customer. The one in the backup when left out"), text("name", "Name of the new customer"),
			text("short", "Short name for folders and databases. The one in the backup when it is free").as("account"), {name: "package", kind: "package", about: "Name of the package for the new customer, from list_packages", to: "plan"}, yes("invite", "Send a letter with a link to choose the password")}},
		tool{name: "drop_import", about: "Throws away what was fetched. What was taken over already stays.", method: act, path: "/import/drop", danger: true, args: []arg{argFor}},
		tool{name: "move_account", about: "Moves an account with everything it has to another server of this panel. Its websites keep running and are away only for the last round. The old copy stays and passes visitors on. show_account tells how far it is and what is left to do.", role: panel.Admin, method: act, path: "/customers/{account}/move", danger: true, args: []arg{argPerson, num("server", "The number of the new server from list_servers").must()}},
		tool{name: "remove_old_copy", about: "Deletes what a moved account left on its old server. It is refused while names still lead there.", role: panel.Admin, method: act, path: "/customers/{account}/move/clear", danger: true, args: []arg{argPerson, yes("anyway", "Even if names still lead there")}},
		tool{name: "backup_panel", about: "Makes a backup of the panel itself: its accounts, settings and keys, encrypted with the password from the page of the backup places.", role: panel.Admin, method: act, path: "/backups/panel"},
	)
}

func shortBackups(_ *req, raw []byte, _ map[string]any) (any, error) {
	return only(raw, "vault", "backups", "copies", "plan", "places")
}

func shortPlaces(_ *req, raw []byte, _ map[string]any) (any, error) {
	return only(raw, "places", "others", "most", "copies")
}

func importState(_ *req, raw []byte, _ map[string]any) (any, error) {
	m, err := only(raw, "import")
	if err == nil && string(m["import"]) == "null" {
		return "Nothing was fetched or uploaded.", nil
	}
	return m["import"], err
}

// only keeps some parts of a page.
func only(raw []byte, names ...string) (map[string]json.RawMessage, error) {
	var all map[string]json.RawMessage
	if err := json.Unmarshal(raw, &all); err != nil {
		return nil, err
	}
	out := map[string]json.RawMessage{}
	for _, n := range names {
		if v, ok := all[n]; ok {
			out[n] = v
		}
	}
	return out, nil
}
