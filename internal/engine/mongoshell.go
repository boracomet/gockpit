package engine

import (
	"regexp"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/boracomet/gockpit/internal/core"
)

// What people type for MongoDB is what they know from its own shell: db.people.find({age: {$gt: 30}}).sort({name: 1}).
// It is no program, only these few forms, and every one becomes one command. A command in JSON works too.

func badMongo() error {
	return core.Bad("sql", core.T(`Write show collections, a line such as db.people.find({age: {$gt: 30}}).limit(20), or a command such as {"count": "people"}.`,
		`show collections, db.people.find({age: {$gt: 30}}).limit(20) gibi bir satır ya da {"count": "people"} gibi bir komut yazın.`))
}

var (
	reMongoCall = regexp.MustCompile(`^db(?:\.getCollection\((?:"([^"]+)"|'([^']+)')\)|\.([\w.-]+?))\.(\w+)\(`)
	reMongoMore = regexp.MustCompile(`^\.(\w+)\(`)
)

// mongoAsk turns a line into a command. Nothing and no error means: list the collections.
func mongoAsk(q string) (bson.D, error) {
	q = strings.TrimSuffix(strings.TrimSpace(q), ";")
	if f := strings.Fields(q); len(f) == 2 && f[0] == "show" && (f[1] == "collections" || f[1] == "tables") {
		return nil, nil
	}
	if strings.HasPrefix(q, "{") {
		args, rest, ok := mongoArgs(q + ")")
		if !ok || rest != "" || len(args) != 1 {
			return nil, badMongo()
		}
		d, ok := args[0].(bson.D)
		if !ok || len(d) == 0 {
			return nil, badMongo()
		}
		return d, nil
	}
	m := reMongoCall.FindStringSubmatch(q)
	if m == nil {
		return nil, badMongo()
	}
	coll := m[1] + m[2] + m[3]
	args, rest, ok := mongoArgs(q[len(m[0]):])
	if !ok {
		return nil, badMongo()
	}
	arg := func(i int) any {
		if i < len(args) {
			return args[i]
		}
		return bson.D{}
	}
	one := func(limit int, multi bool) (bson.D, error) {
		switch m[4] {
		case "updateOne", "updateMany", "replaceOne":
			if len(args) < 2 {
				return nil, badMongo()
			}
			u := bson.D{{Key: "q", Value: args[0]}, {Key: "u", Value: args[1]}, {Key: "multi", Value: multi}}
			if o, ok := arg(2).(bson.D); ok {
				u = append(u, o...)
			}
			return bson.D{{Key: "update", Value: coll}, {Key: "updates", Value: bson.A{u}}}, nil
		}
		if len(args) == 0 { // an empty pair of brackets deletes nothing, {} deletes everything
			return nil, badMongo()
		}
		return bson.D{{Key: "delete", Value: coll}, {Key: "deletes", Value: bson.A{bson.D{{Key: "q", Value: args[0]}, {Key: "limit", Value: limit}}}}}, nil
	}
	var d bson.D
	var err error
	switch m[4] {
	case "find", "findOne":
		d = bson.D{{Key: "find", Value: coll}, {Key: "filter", Value: arg(0)}}
		if len(args) > 1 {
			d = append(d, bson.E{Key: "projection", Value: args[1]})
		}
		if m[4] == "findOne" {
			d = append(d, bson.E{Key: "limit", Value: 1})
		}
		for rest != "" {
			n := reMongoMore.FindStringSubmatch(rest)
			if n == nil {
				return nil, badMongo()
			}
			var more []any
			if more, rest, ok = mongoArgs(rest[len(n[0]):]); !ok || len(more) > 1 {
				return nil, badMongo()
			}
			switch n[1] {
			case "sort", "limit", "skip", "hint", "collation":
				if len(more) != 1 {
					return nil, badMongo()
				}
				d = append(d, bson.E{Key: n[1], Value: more[0]})
			case "count":
				return bson.D{{Key: "count", Value: coll}, {Key: "query", Value: arg(0)}}, nil
			case "toArray", "pretty":
			default:
				return nil, badMongo()
			}
		}
		return d, nil
	case "aggregate":
		steps, ok := arg(0).(bson.A)
		if !ok {
			return nil, badMongo()
		}
		d = bson.D{{Key: "aggregate", Value: coll}, {Key: "pipeline", Value: steps}, {Key: "cursor", Value: bson.D{}}}
	case "countDocuments", "count":
		d = bson.D{{Key: "count", Value: coll}, {Key: "query", Value: arg(0)}}
	case "distinct":
		d = bson.D{{Key: "distinct", Value: coll}, {Key: "key", Value: arg(0)}, {Key: "query", Value: arg(1)}}
	case "insertOne", "insertMany", "insert":
		docs, many := arg(0).(bson.A)
		if !many {
			docs = bson.A{arg(0)}
		}
		d = bson.D{{Key: "insert", Value: coll}, {Key: "documents", Value: docs}}
	case "updateOne", "replaceOne":
		d, err = one(1, false)
	case "updateMany":
		d, err = one(0, true)
	case "deleteOne":
		d, err = one(1, false)
	case "deleteMany":
		d, err = one(0, true)
	case "createIndex":
		keys, ok := arg(0).(bson.D)
		if !ok || len(keys) == 0 {
			return nil, badMongo()
		}
		name := ""
		for _, k := range keys {
			name += "_" + k.Key
		}
		ix := bson.D{{Key: "key", Value: keys}, {Key: "name", Value: strings.TrimPrefix(name, "_")}}
		if o, ok := arg(1).(bson.D); ok {
			ix = append(ix, o...)
		}
		d = bson.D{{Key: "createIndexes", Value: coll}, {Key: "indexes", Value: bson.A{ix}}}
	case "getIndexes":
		d = bson.D{{Key: "listIndexes", Value: coll}}
	case "drop":
		d = bson.D{{Key: "drop", Value: coll}}
	default:
		return nil, badMongo()
	}
	if rest != "" && err == nil {
		err = badMongo()
	}
	return d, err
}

// mongoArgs reads what stands between brackets, up to the closing one, and returns what follows it.
func mongoArgs(s string) (args []any, rest string, ok bool) {
	strict, n := mongoJSON(s)
	if n < 0 {
		return nil, "", false
	}
	var in struct {
		V bson.A `bson:"v"`
	}
	if err := bson.UnmarshalExtJSON([]byte(`{"v":[`+strict+`]}`), false, &in); err != nil {
		return nil, "", false
	}
	return in.V, strings.TrimSpace(s[n:]), true
}

var (
	reWord  = regexp.MustCompile(`^[A-Za-z_$][\w$]*`)
	reNamed = regexp.MustCompile(`^(?:new )?(ObjectId|ISODate|Date|NumberLong|NumberInt|NumberDecimal|UUID)\(\s*("[^"\\]*"|'[^'\\]*'|-?\d+)\s*\)`)
	reColon = regexp.MustCompile(`^\s*:`)
	reNum   = regexp.MustCompile(`^-?\d+(?:\.\d+)?(?:[eE][+-]?\d+)?`)
)

// mongoJSON makes JSON out of the way people write it in a shell: names without quotes, single quotes, ObjectId("…").
// It stops at the bracket that closes the call and says how far it came, -1 when none does.
func mongoJSON(s string) (string, int) {
	var b strings.Builder
	depth := 0
	for i := 0; i < len(s); {
		switch c := s[i]; {
		case c == '"' || c == '\'':
			b.WriteByte('"')
			for i++; ; i++ {
				if i >= len(s) {
					return "", -1
				}
				if s[i] == c {
					break
				}
				switch {
				case s[i] == '\\' && i+1 < len(s) && s[i+1] == '\'': // JSON knows no \'
					i++
					b.WriteByte('\'')
				case s[i] == '\\' && i+1 < len(s):
					b.WriteByte('\\')
					i++
					b.WriteByte(s[i])
				case s[i] == '"':
					b.WriteString(`\"`)
				default:
					b.WriteByte(s[i])
				}
			}
			b.WriteByte('"')
			i++
		case c == ')' && depth == 0:
			return b.String(), i + 1
		case c == '(' || c == ')':
			return "", -1
		case strings.IndexByte("{[", c) >= 0:
			depth++
			b.WriteByte(c)
			i++
		case strings.IndexByte("}]", c) >= 0:
			depth--
			b.WriteByte(c)
			i++
		default:
			if m := reNamed.FindStringSubmatch(s[i:]); m != nil {
				v := `"` + strings.Trim(m[2], `"'`) + `"`
				b.WriteString(`{"` + map[string]string{"ObjectId": "$oid", "ISODate": "$date", "Date": "$date", "NumberLong": "$numberLong", "NumberInt": "$numberInt", "NumberDecimal": "$numberDecimal", "UUID": "$uuid"}[m[1]] + `":` + v + `}`)
				i += len(m[0])
				continue
			}
			if w := reNum.FindString(s[i:]); w != "" {
				b.WriteString(w)
				i += len(w)
				continue
			}
			w := reWord.FindString(s[i:])
			if w == "" {
				b.WriteByte(c)
				i++
				continue
			}
			i += len(w)
			if reColon.MatchString(s[i:]) {
				w = `"` + w + `"`
			} else if w != "true" && w != "false" && w != "null" {
				return "", -1
			}
			b.WriteString(w)
		}
	}
	return "", -1
}
