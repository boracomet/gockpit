# webmail.sh URL [TO SUBJECT]: signs in to mail in the browser with a ticket, like a browser would, sends a letter from
# there and goes on to the page of the panel. Runs inside a lab server.
jar=$(mktemp); c() { curl -sk -m 20 -b $jar -c $jar "$@"; }
at=${1%%/\?*}
c -L "$1" > /tmp/web.html
grep -q rcmloginuser /tmp/web.html && { echo "sign-in refused"; exit 1; }
grep -o 'header-title username[^<]*' /tmp/web.html | sed 's/.*>/signed in as /'
[ -z "$2" ] || {
  c -L "$at/?_task=mail&_action=compose" > /tmp/compose.html
  token=$(grep -o 'name="_token" value="[^"]*"' /tmp/compose.html | head -1 | cut -d'"' -f4); id=$(grep -o 'name="_id" value="[^"]*"' /tmp/compose.html | head -1 | cut -d'"' -f4)
  from=$(grep -A3 'name="_from"' /tmp/compose.html | grep -o '<option value="[0-9]*"' | head -1 | cut -d'"' -f2)
  c "$at/?_task=mail&_action=send" --data-urlencode "_token=$token" -d "_id=$id&_from=$from&_is_html=0&_draft_saveid=&_task=mail&_action=send" --data-urlencode "_to=$2" --data-urlencode "_subject=$3" --data-urlencode "_message=webmail" | grep -o 'sent_successfully[^)]*\|display_message([^)]*' | head -2
}
back=$(c "$at/?_task=settings&_action=plugin.panel" | grep -o 'https://[^"]*' | sed 's/\\u0026/\&/g')
echo "the panel: ${back%%\?*}"
c -L "$back" | grep -o '<h1>[^<]*' | sed 's/<h1>/page of /'
