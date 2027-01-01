install() {
	add
	password
}
add() {
	cd "$S"
	quiet pip install --disable-pip-version-check -q "jupyterlab==$VERSION"
	mkdir -p work jupyter/kernels/python3
	# What runs the cells opens a port for what child processes print on their own. A site has one port and that is taken,
	# so it does without. The debugger needs one too.
	cat >jupyter/kernels/python3/kernel.json <<-'END'
		{"argv": ["python", "{resource_dir}/start.py", "-f", "{connection_file}"], "display_name": "Python 3", "language": "python", "metadata": {"debugger": false}}
	END
	cat >jupyter/kernels/python3/start.py <<-'END'
		from ipykernel import kernelapp


		class Printer(kernelapp.IOPubThread):
		    def __init__(self, socket, pipe=False, **more):
		        super().__init__(socket, pipe=False, **more)


		kernelapp.IOPubThread = Printer
		kernelapp.launch_new_instance()
	END
}
password() {
	cd "$S"
	P=$PASS python -c 'import os; from jupyter_server.auth import passwd; print(passwd(os.environ["P"]))' >"$T/pass"
	private jupyter.py <<-END
		c = get_config()
		c.ServerApp.ip = "127.0.0.1"
		c.ServerApp.open_browser = False
		c.ServerApp.allow_remote_access = True
		c.ServerApp.trust_xheaders = True
		c.ServerApp.root_dir = "$S/work"
		c.IdentityProvider.token = ""
		# A site opens one port only, and no other customer shall reach what runs the cells.
		c.KernelManager.transport = "ipc"
		c.PasswordIdentityProvider.hashed_password = "$(cat "$T/pass")"
	END
}
version() { cd "$S" && python -c "from importlib.metadata import version; print(version('jupyterlab'))"; }
update() { add; }
moved() { venv; sed -i "s|^c.ServerApp.root_dir = .*|c.ServerApp.root_dir = \"$S/work\"|" "$S/jupyter.py"; }
