"""publish.py OUT: sends the theme and the guides to gockpit.com (Pursae). OUT is what `node theme.mjs OUT FILM` made.

The key never lies in the project: GOCKPIT_SITE_AUTH names a file for curl (-K) with the line: header = "Authorization: Basic …"
Pages that are there are changed, new ones are made; nothing is deleted.
"""
import base64, io, json, os, pathlib, subprocess, sys, zipfile

SITE = 'https://gockpit.com'
out = pathlib.Path(sys.argv[1]).resolve()


def call(tool, args):
    ask = json.dumps({'jsonrpc': '2.0', 'id': 1, 'method': 'tools/call', 'params': {'name': tool, 'arguments': args}})
    r = subprocess.run(['curl', '-sS', '-m', '60', '-K', os.environ['GOCKPIT_SITE_AUTH'], '-H', 'Content-Type: application/json', '-H', 'Accept: application/json, text/event-stream', '--data-binary', '@-', SITE + '/wp-json/pursae/v1/mcp'], input=ask.encode(), capture_output=True, check=True).stdout.decode()
    j = json.loads('\n'.join(l[6:] for l in r.splitlines() if l.startswith('data: ')) or r)
    text = '\n'.join(c.get('text', '') for c in j.get('result', {}).get('content', []))
    if 'error' in j or j['result'].get('isError'): sys.exit(f'{tool}: {j.get("error") or text}'[:400])
    return json.loads(text)


box = io.BytesIO()
with zipfile.ZipFile(box, 'w', zipfile.ZIP_DEFLATED) as z:
    for f in sorted(out.rglob('*')):
        if f.is_file(): z.write(f, f.relative_to(out))
print('theme', call('install_theme', {'package': base64.b64encode(box.getvalue()).decode(), 'activate': True})['version'])

there, n = {}, 1
while True:
    page = call('list_pages', {'status': 'any', 'per_page': 100, 'page': n})
    there.update({(p.get('parent', 0), p['slug']): p for p in page})
    if len(page) < 100: break
    n += 1
top = {'en': 0, 'tr': there[0, 'tr']['id']}
picture = {l: there[0, s]['featured_media'] for l, s in (('en', 'gockpit'), ('tr', 'tr'))}
root = {}
for p in json.loads((out.parent / 'docs' / 'pages.json').read_text()):
    l, start = p['lang'], p['slug'] == 'docs'
    up = top[l] if start else root[l]
    new = {'title': p['title'], 'slug': p['slug'], 'parent': up, 'status': 'publish', 'template': 'docs-' + l, 'comment_status': 'closed', 'featured_media': picture[l], 'content': f'<!-- wp:html -->\n{p["content"]}\n<!-- /wp:html -->'}
    old = there.get((up, p['slug']))
    i = call('update_page', {'id': old['id'], **new})['id'] if old else call('create_page', new)['id']
    if start: root[l] = i
    call('seo_update_meta', {'id': i, 'fields': {'title': p['seo'], 'description': p['description']}})
    print(l, p['slug'], i)
call('cache_purge', {'all': True})
