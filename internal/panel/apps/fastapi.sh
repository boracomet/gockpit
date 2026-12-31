install() {
	cd "$S"
	if [ "$PACKAGE" = flask ]; then
		quiet pip install --disable-pip-version-check -q "flask==$VERSION" gunicorn
		printf 'from flask import Flask\n\napp = Flask(__name__)\n\n\n@app.get("/")\ndef home():\n    return "Hello world"\n' >main.py
	else
		quiet pip install --disable-pip-version-check -q "fastapi==$VERSION" uvicorn
		printf 'from fastapi import FastAPI\n\napp = FastAPI()\n\n\n@app.get("/")\ndef home():\n    return {"hello": "world"}\n' >main.py
	fi
	pip freeze >requirements.txt
}
version() { cd "$S" && python -c "from importlib.metadata import version; print(version('$PACKAGE'))"; }
