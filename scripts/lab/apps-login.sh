#!/bin/bash
# apps-login.sh NAME…: really uses the programs. Each one is installed, lets its owner in with the password of the installation and nobody
# with a wrong one, and then does a piece of its work: a cell of JupyterLab, a workflow of n8n, the files of a phone in Nextcloud.
# WEB=openlitespeed makes the site first and lets that web server run it, as somebody does who chose it.
. "$(dirname "$0")/lib.sh"; command -v sqlite3 >/dev/null || { apt-get update -qq; apt-get install -y -qq sqlite3; } >/dev/null 2>&1
g plans set Starter --domains 60 --ram 3G --databases 60 >/dev/null # room for all of them
DB=/var/lib/gockpit/panel.db; P=Kurulum-parola-9z; T=$(mktemp -d); chmod 711 "$T"
of() { sqlite3 -cmd '.timeout 20000' $DB "select $1 from apps a join sites s on s.id=a.site where s.domain='$d'"; }
c() { curl -sk -m 60 -b $T/jar -c $T/jar --resolve $d:443:127.0.0.1 "$@"; }
js() { c -H 'Content-Type: application/json' -H "Origin: https://$d" -H 'browser-id: lab' "$@"; }
# cell PORT PASSWORD signs in to JupyterLab and lets it work something out.
cat > $T/cell.py <<'END'
import sys,json,uuid,asyncio,http.cookiejar,urllib.request,urllib.parse
port,pw=sys.argv[1:3]; base=f'http://127.0.0.1:{port}'
jar=http.cookiejar.CookieJar(); op=urllib.request.build_opener(urllib.request.HTTPCookieProcessor(jar))
op.open(base+'/login').read(); x=next(c.value for c in jar if c.name=='_xsrf')
op.open(base+'/login',urllib.parse.urlencode({'_xsrf':x,'password':pw}).encode()).read()
ck='; '.join(f'{c.name}={c.value}' for c in jar); x=next(c.value for c in jar if c.name=='_xsrf')
def ask(path,data=None):
    r=urllib.request.Request(base+path,data=None if data is None else json.dumps(data).encode(),headers={'X-XSRFToken':x,'Content-Type':'application/json'}); return json.load(op.open(r,timeout=60))
k=ask('/api/kernels',{'name':'python3'})
from tornado.websocket import websocket_connect
from tornado.httpclient import HTTPRequest
async def go():
    ws=await websocket_connect(HTTPRequest(f'ws://127.0.0.1:{port}/api/kernels/{k["id"]}/channels',headers={'Cookie':ck,'Origin':base}))
    m=uuid.uuid4().hex
    await ws.write_message(json.dumps({'header':{'msg_id':m,'username':'','session':m,'msg_type':'execute_request','version':'5.3'},'parent_header':{},'metadata':{},'channel':'shell','content':{'code':'print(6*7)','silent':False,'store_history':False,'user_expressions':{},'allow_stdin':False}}))
    while True:
        r=await asyncio.wait_for(ws.read_message(),25)
        if r is None: print('closed'); return
        r=json.loads(r) if isinstance(r,str) else {}
        if r.get('msg_type')=='stream': print('the cell says',r['content']['text'].strip()); return
try: asyncio.run(go())
except Exception as e: print('no answer from the cell:',type(e).__name__, e)
END
cat > $T/flow.json <<'END'
{"name":"deneme","nodes":[{"id":"a1","name":"Webhook","type":"n8n-nodes-base.webhook","typeVersion":2,"position":[0,0],"webhookId":"deneme-kod","parameters":{"path":"deneme-kod","responseMode":"lastNode"}},{"id":"a2","name":"Code","type":"n8n-nodes-base.code","typeVersion":2,"position":[200,0],"parameters":{"jsCode":"return [{json:{sonuc: 6*7}}];"}}],"connections":{"Webhook":{"main":[[{"node":"Code","type":"main","index":0}]]}},"settings":{}}
END
# try PASSWORD signs in the way a browser or a program would.
try() { rm -f $T/jar; case $n in
	cloudreve) js https://$d/api/v4/session/token -d "{\"email\":\"$A\",\"password\":\"$1\"}" | grep -q '"access_token"' ;;
	gokapi) k=$(c https://$d/login | grep -o 'name="csrf-token" value="[^"]*"' | cut -d'"' -f4); c -L -o $T/page https://$d/login --data-urlencode "csrf-token=$k" -H "Origin: https://$d" -H "Referer: https://$d/login" --data-urlencode "username=$A" --data-urlencode "password=$1"; grep -q session_token $T/jar ;;
	navidrome) js https://$d/auth/login -d "{\"username\":\"$A\",\"password\":\"$1\"}" | grep -q '"token"' ;;
	wikijs) js https://$d/graphql -d "{\"query\":\"mutation(\$u:String!,\$p:String!){authentication{login(username:\$u,password:\$p,strategy:\\\"local\\\"){responseResult{succeeded} jwt}}}\",\"variables\":{\"u\":\"$A\",\"p\":\"$1\"}}" | grep -q '"succeeded":true' ;;
	nextcloud) c -u "$A:$1" -H 'OCS-APIRequest: true' "https://$d/ocs/v2.php/cloud/user?format=json" | grep -q "\"id\":\"$A\"" ;;
	moodle) k=$(c https://$d/login/index.php | grep -o 'name="logintoken" value="[^"]*"' | head -1 | cut -d'"' -f4); c -L -o $T/page https://$d/login/index.php --data-urlencode "username=$A" --data-urlencode "password=$1" --data-urlencode "logintoken=$k"; grep -q 'login/logout.php' $T/page ;;
	answer) js https://$d/answer/api/v1/user/login/email -d "{\"e_mail\":\"$A\",\"pass\":\"$1\"}" | grep -q '"access_token":"[^"]' ;;
	radicale) [ "$(c -u "$A:$1" -X PROPFIND -H 'Depth: 0' -o /dev/null -w '%{http_code}' https://$d/$A/)" = 207 ] ;;
	changedetection) k=$(c -L https://$d/login | grep -o 'name="csrf_token"[^>]*value="[^"]*"' | head -1 | sed 's/.*value="//;s/"$//'); c -L -o $T/page https://$d/login -H "Referer: https://$d/login" --data-urlencode "password=$1" --data-urlencode "csrf_token=$k"; grep -q 'logout' $T/page ;;
	miniflux) c -u "$A:$1" https://$d/v1/me | grep -q "\"username\":\"$A\"" ;;
	wakapi) c -o /dev/null https://$d/login; c -o $T/page -D $T/head https://$d/login -H "Origin: https://$d" --data-urlencode "username=$A" --data-urlencode "password=$1"; grep -q wakapi_auth $T/jar ;;
	wallabag) k=$(c https://$d/login | grep -o 'name="_csrf_token"[^>]*value="[^"]*"' | head -1 | sed 's/.*value="//;s/"$//'); c -o $T/page https://$d/login_check -H "Origin: https://$d" -H "Referer: https://$d/login" --data-urlencode "_username=$A" --data-urlencode "_password=$1" --data-urlencode "_csrf_token=$k"; c -L https://$d/ | grep -q '/logout' ;;
	wordpress|woocommerce) c -o /dev/null https://$d/wp-login.php; c -o $T/page https://$d/wp-login.php -b 'wordpress_test_cookie=WP+Cookie+check' --data-urlencode "log=$A" --data-urlencode "pwd=$1" -d 'testcookie=1'; grep -q wordpress_logged_in $T/jar ;;
	nodered) js https://$d/auth/token -d "{\"client_id\":\"node-red-admin\",\"grant_type\":\"password\",\"scope\":\"*\",\"username\":\"$A\",\"password\":\"$1\"}" | grep -q access_token ;;
	n8n) js https://$d/rest/login -d "{\"emailOrLdapLoginId\":\"$A\",\"password\":\"$1\"}" | grep -q '"email"' ;;
	jupyterlab) p=$(systemctl show gockpit-site-$(of s.id) -p SocketBindAllow --value | grep -o '[0-9]\+$'); runuser -u ali -- /home/ali/sites/$d/.venv/bin/python $T/cell.py $p "$1" 2>&1 | tee $T/page | grep -q 'the cell says 42' ;;
	*) return 2 ;;
	esac; }
# work does something with the program after its owner is in.
work() { case $n in
	nextcloud) u=https://$d/remote.php/dav/files/$A; head -c 300000 /dev/urandom > $T/foto.jpg # a picture must not be taken for a file of the site
		[ "$(c -u "$A:$P" -X PROPFIND -H 'Depth: 0' -o $T/page -w '%{http_code}' $u/)" = 207 ] && [ "$(c -u "$A:$P" -T $T/foto.jpg -o $T/page -w '%{http_code}' $u/foto.jpg)" = 201 ] &&
			c -u "$A:$P" -o $T/back $u/foto.jpg && cmp $T/foto.jpg $T/back && { rm -f $T/jar; [ "$(c -o $T/page -w '%{http_code}' $u/foto.jpg)" = 401 ]; } ;; # and no stranger gets it
	n8n) js https://$d/rest/workflows -d @$T/flow.json -o $T/w; read w v < <(python3 -I -c 'import json,sys; x=json.load(open(sys.argv[1]))["data"]; print(x["id"],x["versionId"])' $T/w)
		js https://$d/rest/workflows/$w/activate -d "{\"versionId\":\"$v\"}" -o /dev/null; sleep 2; c https://$d/webhook/deneme-kod | tee $T/page | grep -q '"sonuc":42' ;;
	osticket) c https://$d/ajax.php/config/client | tee $T/page | grep -q '"html_thread"' ;;
	mediawiki) c "https://$d/rest.php/v1/search/title?q=Main&limit=3" | tee $T/page | grep -q '"Main_Page"' ;;
	*) return 2 ;;
	esac; }
for n; do
	d=giris-$n.lab.test; g sites remove $d --yes --files --databases >/dev/null 2>&1
	[ -n "$WEB" ] && { g sites add $d --user ali@lab.test --web $WEB --php ${PHP:-8.4} >/dev/null 2>&1 || { no "$n: no site on $WEB"; continue; }; }
	o=$(timeout 1200 gockpit apps add $n $d --user ali@lab.test --title "Kahve & Co" --email ali@example.com --password $P --en 2>&1) || { no "$n: not installed: $(tail -c 300 <<<"$o")"; continue; }
	A=$(of admin); rm -f $T/jar
	for i in $(seq 60); do [ "$(c -L -o /dev/null -w '%{http_code}' https://$d/)" = 200 ] && break; sleep 1; done
	try $P; a=$?; try yanlis-Parola-1; b=$?
	case $a$b in 01) echo "ok   $n: $A signs in, a wrong password is refused" ;; 22) echo "     $n: no sign-in is written here" ;; *) no "$n ($A): with the right password $a, with a wrong one $b; 0 is in" ;; esac
	w=$(sqlite3 $DB "select json_extract(spec,'$.web') from sites where domain='$d'"); [ "$w" = "${WEB:-$w}" ] || no "$n: runs on $w"
	[ $a = 0 ] && try $P; work; case $? in 0) echo "ok   $n: does its work" ;; 2) ;; *) no "$n: does not do its work: $(head -c 300 $T/page)" ;; esac
	g sites remove $d --yes --files --databases >/dev/null 2>&1
done
rm -rf "$T"
[ -s $fails ] && { echo "$(wc -l < $fails) not as it should be"; exit 1; }; echo "all good"
