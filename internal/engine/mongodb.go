package engine

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/boracomet/gockpit/internal/brand"
	"github.com/boracomet/gockpit/internal/core"
)

// MongoDB. Its maker publishes a build for every system and processor it supports, with the sums of all of them.

const (
	mongoPort  = 27017
	mongoAdmin = brand.Bin // the administrator inside MongoDB
)

func init() {
	makers["mongodb"] = maker{name: "mongodb", title: "MongoDB", port: mongoPort, need: 1200 << 20, why: whyNoMongo, find: findMongo, unpack: unpackMongo,
		packages: []string{"libcurl4t64|libcurl4", "libssl3t64|libssl3"}, begin: beginMongo,
		alive: func(ctx context.Context) error { return withMongo(ctx, func(c *mongo.Client) error { return nil }) },
		held: func(ctx context.Context) ([]string, error) {
			all, err := kinds["mongodb"].sizes(ctx)
			out := []string{}
			for n := range all {
				out = append(out, n)
			}
			return out, err
		}}
}

// mongoTarget is the build for this system. Debian on ARM has none, but the ones for Ubuntu that use the same or older
// libraries run there too.
func mongoTarget(id, version, arch string) (target string, foreign bool) {
	major, _, _ := strings.Cut(version, ".")
	if id == "ubuntu" {
		return "ubuntu" + strings.ReplaceAll(version, ".", ""), false
	}
	if arch == "aarch64" {
		return map[string]string{"12": "ubuntu2204", "13": "ubuntu2404"}[major], true
	}
	return "debian" + major, false
}

func whyNoMongo() core.Text {
	os := osRelease()
	target, _ := mongoTarget(os["ID"], os["VERSION_ID"], arch())
	if !slices.Contains([]string{"debian12", "debian13", "ubuntu2204", "ubuntu2404", "ubuntu2604"}, target) {
		return core.Tf("MongoDB publishes no version for %s on this kind of processor.", "MongoDB, bu işlemci türünde %s için bir sürüm yayımlamıyor.", os["PRETTY_NAME"])
	}
	if runtime.GOARCH == "amd64" && !cpuCan("avx") || runtime.GOARCH == "arm64" && !cpuCan("atomics") {
		return core.T("MongoDB needs a newer processor than the one of this server (AVX, or ARMv8.2). On a virtual server the provider can often switch it on.", "MongoDB bu sunucununkinden daha yeni bir işlemci istiyor (AVX ya da ARMv8.2). Sanal sunucuda bunu çoğu zaman sağlayıcı açabilir.")
	}
	return core.Text{}
}

func mongoNote() core.Text {
	en, tr := "", ""
	os := osRelease()
	if t, foreign := mongoTarget(os["ID"], os["VERSION_ID"], arch()); foreign && t != "" {
		en, tr = " MongoDB has no version for Debian on ARM. The one for Ubuntu runs here, but its maker does not promise that.", " MongoDB'nin ARM üzerinde Debian için sürümü yok. Ubuntu sürümü burada çalışır, ama yayıncısı bunun sözünü vermez."
	}
	return core.Text{EN: "Keeps documents instead of tables, often used with Node.js. Free to use (SSPL licence, not open source in the strict sense). In memory about 200 MB." + en,
		TR: "Tablo yerine belge saklar, Node.js ile sık kullanılır. Kullanımı ücretsizdir (SSPL lisansı, tam anlamıyla açık kaynak değil). Bellekte yaklaşık 200 MB." + tr}
}

type mongoArchive struct {
	URL string `json:"url"`
	Sum string `json:"sha256"`
}

// findMongo takes the newest version of the installed series, or of the newest series that is made to last (8.0, 9.0).
func findMongo(ctx context.Context) (from, error) {
	const list = "https://downloads.mongodb.org/current.json"
	var in struct {
		Versions []struct {
			Version    string
			Production bool `json:"production_release"`
			Downloads  []struct {
				Arch, Edition, Target string
				Archive               mongoArchive
			}
		}
	}
	if err := jsonAt(ctx, list, &in); err != nil {
		return from{}, err
	}
	os := osRelease()
	target, _ := mongoTarget(os["ID"], os["VERSION_ID"], arch())
	series := ""
	if now := strings.Split(ownVersion("mongodb"), "."); len(now) == 3 {
		series = now[0] + "." + now[1] + "."
	}
	var f from
	for _, v := range in.Versions {
		if p := strings.Split(v.Version, "."); !v.Production || len(p) != 3 || p[1] != "0" || !strings.HasPrefix(v.Version, series) || newer(v.Version, f.version) <= 0 {
			continue
		}
		for _, d := range v.Downloads {
			if d.Target == target && d.Arch == arch() && d.Edition == "targeted" && len(d.Archive.Sum) == 64 {
				f = from{version: v.Version, url: d.Archive.URL, sum: d.Archive.Sum}
			}
		}
	}
	if f.version == "" {
		return f, away(list, fmt.Errorf("no version for %s on %s", target, arch()))
	}
	tools, err := findMongoTools(ctx, target)
	f.also = []from{tools}
	return f, err
}

// findMongoTools finds the programs that write and read backups. They have versions of their own and come along with every
// new version of the server.
func findMongoTools(ctx context.Context, target string) (from, error) {
	const list = "https://downloads.mongodb.org/tools/db/release.json"
	var in struct {
		Versions []struct {
			Version   string
			Downloads []struct {
				Name, Arch string
				Archive    mongoArchive
			}
		}
	}
	if err := jsonAt(ctx, list, &in); err != nil {
		return from{}, err
	}
	if target == "ubuntu2604" {
		target = "ubuntu2404" // the tools have no build of their own for it yet
	}
	for _, v := range in.Versions {
		for _, d := range v.Downloads {
			if d.Name == target && (d.Arch == runtime.GOARCH || d.Arch == arch()) && len(d.Archive.Sum) == 64 {
				return from{version: v.Version, url: d.Archive.URL, sum: d.Archive.Sum}, nil
			}
		}
	}
	return from{}, away(list, fmt.Errorf("no tools for %s on %s", target, arch()))
}

func unpackMongo(ctx context.Context, files []string, dir string) error {
	args := []string{"-C", dir, "--strip-components=1", "--no-same-owner", "--no-same-permissions", "--wildcards"}
	return errors.Join(run(ctx, "tar", append([]string{"-xzf", files[0]}, append(args, "*/bin/mongod", "*/LICENSE*", "*/THIRD-PARTY-NOTICES")...)...),
		run(ctx, "tar", append([]string{"-xzf", files[1]}, append(args, "*/bin/mongodump", "*/bin/mongorestore")...)...))
}

func beginMongo(ctx context.Context) error {
	const name = "mongodb"
	conf, bin := ownEtc(name)+"/mongod.conf", ownBin(name, "mongod")
	// Programs a customer hands to the database would run inside it, next to everybody else's data, so that is off.
	if _, err := write(conf, `# Written by the panel.
storage:
  dbPath: `+ownData(name)+`
  wiredTiger:
    engineConfig:
      cacheSizeGB: 0.25
net:
  port: `+strconv.Itoa(mongoPort)+`
  bindIp: 127.0.0.1
  maxIncomingConnections: 500
  unixDomainSocket:
    enabled: false
security:
  authorization: enabled
  javascriptEnabled: false
setParameter:
  diagnosticDataCollectionEnabled: false
`, 0o644); err != nil {
		return err
	}
	// MongoDB lets in whoever comes first until there is an administrator. So the first start happens in its own folder,
	// which nobody else can enter.
	sock, pw := ownData(name)+"/first.sock", core.Secret(30)
	at := options.Client().ApplyURI("mongodb://" + url.PathEscape(sock)).SetDirect(true)
	if err := aside(ctx, dbUser(name), []string{bin, "--dbpath", ownData(name), "--bind_ip", sock, "--port", "27018", "--setParameter", "diagnosticDataCollectionEnabled=false"},
		func() error { return mongoDo(ctx, at, func(*mongo.Client) error { return nil }) },
		func() error {
			return mongoDo(ctx, at, func(c *mongo.Client) error {
				return c.Database("admin").RunCommand(ctx, bson.D{{Key: "createUser", Value: mongoAdmin}, {Key: "pwd", Value: pw}, {Key: "roles", Value: bson.A{"root"}}}).Err()
			})
		}); err != nil {
		return err
	}
	if _, err := write(ownEtc(name)+"/admin", pw+"\n", 0o600); err != nil {
		return err
	}
	return writeUnit(name, "MongoDB", bin+" --config "+conf)
}

func mongoDo(ctx context.Context, at *options.ClientOptions, f func(*mongo.Client) error) error {
	c, err := mongo.Connect(at.SetServerSelectionTimeout(3 * time.Second).SetMaxPoolSize(2).SetTimeout(time.Minute))
	if err != nil {
		return err
	}
	defer func() { _ = c.Disconnect(context.WithoutCancel(ctx)) }()
	if err := c.Ping(ctx, nil); err != nil {
		return err
	}
	return f(c)
}

func mongoAt(user, password, db string) *options.ClientOptions {
	return options.Client().SetHosts([]string{"127.0.0.1:" + strconv.Itoa(mongoPort)}).SetDirect(true).SetAuth(options.Credential{Username: user, Password: password, AuthSource: db, AuthMechanism: "SCRAM-SHA-256"})
}

// withMongo does something as the administrator.
func withMongo(ctx context.Context, f func(*mongo.Client) error) error {
	pw, err := os.ReadFile(ownEtc("mongodb") + "/admin")
	if err != nil {
		return err
	}
	return mongoDo(ctx, mongoAt(mongoAdmin, strings.TrimSpace(string(pw)), "admin"), f)
}

type mongoKind struct{}

func (mongoKind) name() string { return "MongoDB" }
func (mongoKind) there() bool  { return exists(ownBin("mongodb", "mongod")) }

// addUser makes a user inside a database who can do everything in it, except making more users.
func addUser(ctx context.Context, c *mongo.Client, db, name, password string) error {
	return addUserWith(ctx, c, db, name, password, mongoAll)
}

var mongoAll, mongoRead = bson.A{"readWrite", "dbAdmin"}, bson.A{"read"}

func addUserWith(ctx context.Context, c *mongo.Client, db, name, password string, roles bson.A) error {
	return c.Database(db).RunCommand(ctx, bson.D{{Key: "createUser", Value: name}, {Key: "pwd", Value: password}, {Key: "roles", Value: roles}}).Err()
}

func (mongoKind) create(ctx context.Context, d Database) error {
	return withMongo(ctx, func(c *mongo.Client) error {
		err := addUser(ctx, c, d.Name, d.User, d.Password)
		var ce mongo.CommandError
		if errors.As(err, &ce) && ce.Code == 51003 {
			return core.Conflict(core.T("This name is already taken.", "Bu ad zaten kullanılıyor.")).With(err)
		}
		return err
	})
}

func (mongoKind) drop(ctx context.Context, d Database) error {
	if d.Name == "" {
		d.Name = d.User // a user lives in the database of the same name
	}
	return withMongo(ctx, func(c *mongo.Client) error {
		return errors.Join(c.Database(d.Name).Drop(ctx), c.Database(d.Name).RunCommand(ctx, bson.D{{Key: "dropAllUsersFromDatabase", Value: 1}}).Err())
	})
}

func (mongoKind) password(ctx context.Context, d Database) error {
	return withMongo(ctx, func(c *mongo.Client) error {
		return c.Database(cmp.Or(d.Name, d.User)).RunCommand(ctx, bson.D{{Key: "updateUser", Value: d.User}, {Key: "pwd", Value: d.Password}}).Err()
	})
}

// sizes also names databases that have a user but no content yet: MongoDB makes a database when something goes into it.
func (mongoKind) sizes(ctx context.Context) (map[string]int64, error) {
	m := map[string]int64{}
	return m, withMongo(ctx, func(c *mongo.Client) error {
		var users struct {
			Users []struct {
				DB string `bson:"db"`
			} `bson:"users"`
		}
		if err := c.Database("admin").RunCommand(ctx, bson.D{{Key: "usersInfo", Value: bson.D{{Key: "forAllDBs", Value: true}}}}).Decode(&users); err != nil {
			return err
		}
		for _, u := range users.Users {
			m[u.DB] = 0
		}
		all, err := c.ListDatabases(ctx, bson.D{})
		if err != nil {
			return err
		}
		for _, d := range all.Databases {
			m[d.Name] = d.SizeOnDisk
		}
		for _, own := range []string{"admin", "config", "local"} {
			delete(m, own)
		}
		return nil
	})
}

// mongoWords is how MongoDB keeps the password of a user. The older of the two also depends on the name of the user.
type mongoWords struct {
	User string     `json:"user" bson:"-"`
	Old  *scramWord `json:"old,omitempty" bson:"SCRAM-SHA-1,omitempty"`
	New  *scramWord `json:"new,omitempty" bson:"SCRAM-SHA-256,omitempty"`
}

type scramWord struct {
	Rounds int32  `json:"rounds" bson:"iterationCount"`
	Salt   string `json:"salt" bson:"salt"`
	Stored string `json:"stored" bson:"storedKey"`
	Server string `json:"server" bson:"serverKey"`
}

func (w *scramWord) good() bool {
	for _, s := range []string{w.Salt, w.Stored, w.Server} {
		if b, err := base64.StdEncoding.DecodeString(s); err != nil || len(b) < 12 || len(b) > 64 {
			return false
		}
	}
	return w.Rounds >= 5000 && w.Rounds <= 1_000_000
}

func readMongoWords(stored string) (w mongoWords, ok bool) {
	if len(stored) > 4<<10 || json.Unmarshal([]byte(stored), &w) != nil || w.New == nil && w.Old == nil {
		return w, false
	}
	return w, (w.New == nil || w.New.good()) && (w.Old == nil || w.Old.good())
}

func (mongoKind) good(stored string) bool { _, ok := readMongoWords(stored); return ok }

func (k mongoKind) stored(ctx context.Context, d Database) (stored string) {
	_ = withMongo(ctx, func(c *mongo.Client) error {
		var all struct {
			Users []struct {
				Words mongoWords `bson:"credentials"`
			} `bson:"users"`
		}
		if err := c.Database(d.Name).RunCommand(ctx, bson.D{{Key: "usersInfo", Value: d.User}, {Key: "showCredentials", Value: true}}).Decode(&all); err != nil || len(all.Users) != 1 {
			return err
		}
		w := all.Users[0].Words
		w.User = d.User
		b, err := json.Marshal(w)
		if k.good(string(b)) {
			stored = string(b)
		}
		return err
	})
	return stored
}

// revive does what mongorestore does with users: they go into a collection beside the real one, and MongoDB takes them
// over from there.
func (k mongoKind) revive(ctx context.Context, d Database, stored string) error {
	return k.put(ctx, d, stored, mongoAll)
}

func (k mongoKind) extra(ctx context.Context, d Database, read bool, stored string) error {
	roles := mongoAll
	if read {
		roles = mongoRead
	}
	if d.Password != "" {
		stored = ""
	}
	if err := k.put(ctx, d, stored, roles); err != nil {
		return err
	}
	return withMongo(ctx, func(c *mongo.Client) error {
		change := bson.D{{Key: "updateUser", Value: d.User}, {Key: "roles", Value: roles}}
		if d.Password != "" {
			change = append(change, bson.E{Key: "pwd", Value: d.Password})
		}
		return c.Database(d.Name).RunCommand(ctx, change).Err()
	})
}

func (mongoKind) dropExtra(ctx context.Context, d Database) error {
	return withMongo(ctx, func(c *mongo.Client) error {
		err := c.Database(d.Name).RunCommand(ctx, bson.D{{Key: "dropUser", Value: d.User}}).Err()
		if ce := (mongo.CommandError{}); errors.As(err, &ce) && ce.Code == 11 { // it is not there
			return nil
		}
		return err
	})
}

func (mongoKind) extras(ctx context.Context, d Database) (names []string, err error) {
	return names, withMongo(ctx, func(c *mongo.Client) error {
		var all struct {
			Users []struct {
				User string `bson:"user"`
			} `bson:"users"`
		}
		err := c.Database(d.Name).RunCommand(ctx, bson.D{{Key: "usersInfo", Value: 1}}).Decode(&all)
		for _, u := range all.Users {
			names = append(names, ownNames(u.User, d.Account)...)
		}
		return err
	})
}

// put makes a user when it is missing, and gives it a stored password.
func (mongoKind) put(ctx context.Context, d Database, stored string, roles bson.A) error {
	w, known := readMongoWords(stored)
	if w.User != d.User {
		w.Old = nil
		known = known && w.New != nil
	}
	return withMongo(ctx, func(c *mongo.Client) error {
		var there struct {
			Users []bson.M `bson:"users"`
		}
		if err := c.Database(d.Name).RunCommand(ctx, bson.D{{Key: "usersInfo", Value: d.User}}).Decode(&there); err != nil {
			return err
		}
		if len(there.Users) == 0 {
			if err := addUserWith(ctx, c, d.Name, d.User, core.Secret(20), roles); err != nil {
				return err
			}
		}
		if !known {
			return nil
		}
		admin := c.Database("admin")
		var now bson.M
		if err := admin.Collection("system.users").FindOne(ctx, bson.D{{Key: "_id", Value: d.Name + "." + d.User}}).Decode(&now); err != nil {
			return err
		}
		now["credentials"] = w
		beside := admin.Collection("tempusers")
		defer func() { _ = beside.Drop(context.WithoutCancel(ctx)) }()
		if err := beside.Drop(ctx); err != nil {
			return err
		}
		if _, err := beside.InsertOne(ctx, now); err != nil {
			return err
		}
		// A user that is there already stays as it is, without a word about it. So it goes first.
		db := c.Database(d.Name)
		if err := db.RunCommand(ctx, bson.D{{Key: "dropUser", Value: d.User}}).Err(); err != nil {
			return err
		}
		err := admin.RunCommand(ctx, bson.D{{Key: "_mergeAuthzCollections", Value: 1}, {Key: "tempUsersCollection", Value: "admin.tempusers"}, {Key: "drop", Value: false}, {Key: "db", Value: d.Name}}).Err()
		if err == nil {
			err = db.RunCommand(ctx, bson.D{{Key: "usersInfo", Value: d.User}}).Decode(&there)
		}
		if err == nil && len(there.Users) == 1 {
			return nil
		}
		if err == nil {
			err = core.Conflict(core.T("MongoDB did not take the old password. Set a new one.", "MongoDB eski parolayı almadı. Yeni bir parola verin."))
		}
		return errors.Join(err, addUserWith(context.WithoutCancel(ctx), c, d.Name, d.User, core.Secret(20), roles))
	})
}

func (mongoKind) guest(ctx context.Context, d Database, clean bool) (visitor, error) {
	v := newVisitor()
	v.done = func() {
		ctx := context.WithoutCancel(ctx)
		_ = withMongo(ctx, func(c *mongo.Client) error {
			return c.Database(d.Name).RunCommand(ctx, bson.D{{Key: "dropUser", Value: v.name}}).Err()
		})
	}
	return v, withMongo(ctx, func(c *mongo.Client) error {
		if clean {
			if err := c.Database(d.Name).Drop(ctx); err != nil {
				return err
			}
		}
		return addUser(ctx, c, d.Name, v.name, v.password)
	})
}

// tool runs mongodump or mongorestore as the customer. The password is in a file only the customer can read, because
// everybody can read arguments.
func (mongoKind) tool(ctx context.Context, d Database, v visitor, prog string, args []string, r io.Reader, w io.Writer) error {
	uid, gid, err := idsOf(d.Account)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp("/run", brand.Bin+"-visit-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString("password: " + v.password + "\n")
	if err := errors.Join(err, f.Chown(uid, gid), f.Close()); err != nil {
		return err
	}
	all := append([]string{"--config=" + f.Name(), "--host=127.0.0.1", "--port=" + strconv.Itoa(mongoPort), "--username=" + v.name, "--authenticationDatabase=" + d.Name, "--archive"}, args...)
	return client(ctx, d.Account, "", r, w, append([]string{ownBin("mongodb", prog)}, all...)...)
}

func (k mongoKind) dump(ctx context.Context, d Database, w io.Writer) error {
	v, err := k.guest(ctx, d, false)
	defer v.done()
	if err != nil {
		return err
	}
	return k.tool(ctx, d, v, "mongodump", []string{"--db=" + d.Name}, nil, w)
}

// load puts everything from the file into this one database, whatever it was called where it comes from. Collections of
// the same name are replaced, as a dump of the others does with tables.
func (k mongoKind) load(ctx context.Context, d Database, v visitor, r io.Reader) error {
	return k.tool(ctx, d, v, "mongorestore", []string{"--drop", "--nsFrom=$db$.$coll$", "--nsTo=" + d.Name + ".$coll$", "--nsExclude=admin.*", "--nsExclude=config.*", "--nsExclude=local.*"}, r, io.Discard)
}

func (mongoKind) query(ctx context.Context, d Database, v visitor, q string) ([]Result, error) {
	do, err := mongoAsk(q)
	if err != nil {
		return nil, err
	}
	var out []Result
	err = mongoDo(ctx, mongoAt(v.name, v.password, d.Name), func(c *mongo.Client) error {
		db := c.Database(d.Name)
		if do == nil {
			r, err := mongoTables(ctx, db)
			out = []Result{r}
			return err
		}
		if slices.Contains([]string{"find", "aggregate", "listCollections", "listIndexes"}, do[0].Key) {
			cur, err := db.RunCommandCursor(ctx, do)
			if err != nil {
				return err
			}
			defer cur.Close(ctx)
			r, err := mongoRows(ctx, cur)
			out = []Result{r}
			return err
		}
		var doc bson.D
		if err := db.RunCommand(ctx, do).Decode(&doc); err != nil {
			return err
		}
		r := Result{}
		r.add(doc)
		out = []Result{r}
		return nil
	})
	if err != nil {
		return nil, said(err)
	}
	return out, nil
}

// mongoTables lists the collections with the number of documents and their size, like the tables of the others.
func mongoTables(ctx context.Context, db *mongo.Database) (Result, error) {
	r := Result{Columns: []string{"name", "n", "size"}, Rows: [][]*string{}}
	all, err := db.ListCollectionSpecifications(ctx, bson.D{})
	if err != nil {
		return r, err
	}
	slices.SortFunc(all, func(a, b mongo.CollectionSpecification) int { return strings.Compare(a.Name, b.Name) })
	for _, s := range all {
		if strings.HasPrefix(s.Name, "system.") {
			continue
		}
		var st struct {
			Count int64 `bson:"count"`
			Size  int64 `bson:"storageSize"`
			Index int64 `bson:"totalIndexSize"`
		}
		if s.Type == "collection" {
			_ = db.RunCommand(ctx, bson.D{{Key: "collStats", Value: s.Name}}).Decode(&st)
		}
		name, n, size := s.Name, strconv.FormatInt(st.Count, 10), strconv.FormatInt(st.Size+st.Index, 10)
		r.Rows = append(r.Rows, []*string{&name, &n, &size})
	}
	return r, nil
}

func mongoRows(ctx context.Context, cur *mongo.Cursor) (Result, error) {
	r := Result{Columns: []string{}, Rows: [][]*string{}}
	size := 0
	for cur.Next(ctx) {
		if len(r.Rows) >= mostRows || size > mostBytes {
			r.More = true
			return r, nil
		}
		size += len(cur.Current)
		var doc bson.D
		if err := cur.Decode(&doc); err != nil {
			return r, err
		}
		r.add(doc)
	}
	return r, cur.Err()
}

// add makes a document one line of a table. Fields nobody had before become new columns.
func (r *Result) add(doc bson.D) {
	line := make([]*string, len(r.Columns))
	for _, f := range doc {
		i := slices.Index(r.Columns, f.Key)
		if i < 0 {
			i = len(r.Columns)
			r.Columns = append(r.Columns, f.Key)
			line = append(line, nil)
			for n := range r.Rows {
				r.Rows[n] = append(r.Rows[n], nil)
			}
		}
		line[i] = mongoCell(f.Value)
	}
	r.Rows = append(r.Rows, line)
}

func mongoCell(v any) *string {
	s := ""
	switch x := v.(type) {
	case nil:
		return nil
	case string:
		s = x
	case bson.ObjectID:
		s = x.Hex()
	case bson.DateTime:
		s = x.Time().UTC().Format(time.RFC3339)
	case bson.D, bson.A:
		b, err := bson.MarshalExtJSON(bson.D{{Key: "v", Value: x}}, false, false)
		if err != nil {
			s = fmt.Sprint(x)
			break
		}
		var in struct {
			V json.RawMessage `json:"v"`
		}
		_ = json.Unmarshal(b, &in)
		s = string(in.V)
	default:
		s = fmt.Sprint(x)
	}
	s = cell(s)
	return &s
}
