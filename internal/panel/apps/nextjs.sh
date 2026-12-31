install() {
	mkdir "$T/new"
	quiet npx --yes "create-next-app@$VERSION" "$T/new/app" --yes --js --no-git --use-npm
	NEW=$T/new/app
	put "$S"
	cd "$S"
	quiet npm run build
}
version() { sed -n 's/^ *"version": "\([^"]*\)".*/\1/p' "$S/node_modules/next/package.json" | head -n 1; }
