install() {
	cd "$S"
	quiet pip install --disable-pip-version-check -q "$PACKAGE==$VERSION" gunicorn whitenoise
	if [ "$PACKAGE" = wagtail ]; then
		quiet wagtail start website .
		cat >>website/urls.py <<END

# Pictures and files that were uploaded
from django.urls import re_path
from django.views.static import serve
urlpatterns.insert(0, re_path(r'^media/(?P<path>.*)\$', serve, {'document_root': settings.MEDIA_ROOT}))
END
	else
		quiet django-admin startproject website .
		cat >>website/urls.py <<END

# The first page. Replace it with your own.
from django.http import HttpResponse
urlpatterns += [path('', lambda request: HttpResponse('Django: website/urls.py'))]
END
	fi
	for f in website/settings.py website/settings/base.py; do [ ! -f "$f" ] || SET=$f; done
	sed -i -e "s/^    [\"']django.middleware.security.SecurityMiddleware[\"'],/&\n    'whitenoise.middleware.WhiteNoiseMiddleware',/" "$SET"
	cat >>"$SET" <<END

# From here on written by the panel
DEBUG = False
ALLOWED_HOSTS = ['$HOST', 'www.$HOST', '127.0.0.1']
SECRET_KEY = '$KEY'
STATIC_ROOT = BASE_DIR / 'static'
CSRF_TRUSTED_ORIGINS = ['$URL']
SECURE_PROXY_SSL_HEADER = ('HTTP_X_FORWARDED_PROTO', 'https')
END
	if [ "$PACKAGE" = wagtail ]; then
		cat >>"$SET" <<END
WAGTAIL_SITE_NAME = $(js "$TITLE")
WAGTAILADMIN_BASE_URL = '$URL'
END
		sed -i 's/website\.settings\.dev/website.settings.base/' manage.py website/wsgi.py
	fi
	chmod 640 "$SET"
	pip freeze >requirements.txt
	quiet python manage.py migrate --no-input
	quiet python manage.py collectstatic --no-input
	DJANGO_SUPERUSER_PASSWORD=$PASS quiet python manage.py createsuperuser --no-input --username "$ADMIN" --email "$EMAIL"
}
version() { cd "$S" && python -c "from importlib.metadata import version; print(version('$PACKAGE'))"; }
password() {
	cd "$S"
	N=$ADMIN P=$PASS quiet python manage.py shell -c 'import os; from django.contrib.auth import get_user_model; u = get_user_model().objects.get(username=os.environ["N"]); u.set_password(os.environ["P"]); u.save()'
}
