package docker

// Applications added in 0.15.6: official images at pinned versions (the
// App Center's update check proposes newer ones), data under the app's own
// folder, ports that no other catalog app uses.
func init() {
	Catalog = append(Catalog,
		App{ID: "emby", Name: "Emby", Category: "Media", Description: "Media server for movies, series, music and live TV, with apps for every device.", License: "proprietary", Icon: icon("emby"), WebPort: "WEB_PORT",
			Vars: []AppVar{port("WEB_PORT", "8097"), path("CONFIG_DIR", "Config folder", "/srv/strata/apps/emby/config"), path("MEDIA_DIR", "Media folder", "/srv/strata/media")},
			Compose: `services:
  emby:
    image: emby/embyserver:4.11.0.21
    restart: unless-stopped
    ports:
      - ${WEB_PORT}:8096
    volumes:
      - ${CONFIG_DIR}:/config
      - ${MEDIA_DIR}:/media:ro
    environment:
      - UID=${PUID:-1000}
      - GID=${PGID:-1000}
` + tz},
		App{ID: "overseerr", Name: "Overseerr", Category: "Media", Description: "Requests for movies and series, for Plex.", Icon: icon("overseerr"), WebPort: "WEB_PORT",
			Vars: []AppVar{port("WEB_PORT", "5056"), path("CONFIG_DIR", "Config folder", "/srv/strata/apps/overseerr")},
			Compose: `services:
  overseerr:
    image: sctx/overseerr:1.35.0
    restart: unless-stopped
    ports:
      - ${WEB_PORT}:5055
    volumes:
      - ${CONFIG_DIR}:/app/config
    environment:
` + tz},
		App{ID: "forgejo", Name: "Forgejo", Category: "Development", Description: "Lightweight Git forge: repositories, issues, pull requests and CI, a community fork of Gitea.", Icon: icon("forgejo"), WebPort: "WEB_PORT",
			Vars: []AppVar{port("WEB_PORT", "3007"), port("SSH_PORT", "2223"), path("DATA_DIR", "Data folder", "/srv/strata/apps/forgejo")},
			Compose: `services:
  forgejo:
    image: codeberg.org/forgejo/forgejo:17.0.2
    restart: unless-stopped
    ports:
      - ${WEB_PORT}:3000
      - ${SSH_PORT}:22
    volumes:
      - ${DATA_DIR}:/data
    environment:
      - USER_UID=${PUID:-1000}
      - USER_GID=${PGID:-1000}
      - FORGEJO__server__SSH_PORT=${SSH_PORT}
`},
		App{ID: "fireflyiii", Name: "Firefly III", Category: "Productivity", Description: "Personal finance manager: accounts, budgets, categories and reports.", Icon: icon("firefly-iii"), WebPort: "WEB_PORT",
			Vars: []AppVar{port("WEB_PORT", "8087"), path("DATA_DIR", "Data folder", "/srv/strata/apps/firefly-iii"), secret("DB_PASSWORD", "Database password"), {Key: "APP_KEY", Label: "Encryption key", Type: "password", Length: 32}},
			Compose: `services:
  db:
    image: mariadb:11.8
    restart: unless-stopped
    volumes:
      - ${DATA_DIR}/db:/var/lib/mysql
    environment:
      - MARIADB_RANDOM_ROOT_PASSWORD=yes
      - MARIADB_DATABASE=firefly
      - MARIADB_USER=firefly
      - MARIADB_PASSWORD=${DB_PASSWORD}
  app:
    image: fireflyiii/core:version-6.7.15
    restart: unless-stopped
    depends_on: [db]
    ports:
      - ${WEB_PORT}:8080
    volumes:
      - ${DATA_DIR}/upload:/var/www/html/storage/upload
    environment:
      - APP_KEY=${APP_KEY}
      - DB_CONNECTION=mysql
      - DB_HOST=db
      - DB_PORT=3306
      - DB_DATABASE=firefly
      - DB_USERNAME=firefly
      - DB_PASSWORD=${DB_PASSWORD}
      - TRUSTED_PROXIES=**
` + tz},
		App{ID: "ittools", Name: "IT-Tools", Category: "Development", Description: "Handy tools for developers and admins in the browser: encoders, converters, generators.", Icon: icon("it-tools"), WebPort: "WEB_PORT",
			Vars: []AppVar{port("WEB_PORT", "8099")},
			Compose: `services:
  it-tools:
    image: corentinth/it-tools:2024.10.22-7ca5933
    restart: unless-stopped
    ports:
      - ${WEB_PORT}:80
`},
		App{ID: "freshrss", Name: "FreshRSS", Category: "Productivity", Description: "RSS and Atom feed reader, with mobile apps through its API.", Icon: icon("freshrss"), WebPort: "WEB_PORT",
			Vars: []AppVar{port("WEB_PORT", "8091"), path("DATA_DIR", "Data folder", "/srv/strata/apps/freshrss")},
			Compose: `services:
  freshrss:
    image: freshrss/freshrss:1.31.0
    restart: unless-stopped
    ports:
      - ${WEB_PORT}:80
    volumes:
      - ${DATA_DIR}/data:/var/www/FreshRSS/data
      - ${DATA_DIR}/extensions:/var/www/FreshRSS/extensions
    environment:
      - CRON_MIN=3,33
` + tz},
		App{ID: "wallabag", Name: "Wallabag", Category: "Productivity", Description: "Save web articles to read them later, without distractions.", Before: "First sign-in: wallabag / wallabag. Change this password right after.", Icon: icon("wallabag"), WebPort: "WEB_PORT",
			Vars: []AppVar{port("WEB_PORT", "8092"), path("DATA_DIR", "Data folder", "/srv/strata/apps/wallabag"), {Key: "PUBLIC_URL", Label: "Address of the app as typed in the browser", Default: "http://localhost:8092", Type: "text"}},
			Compose: `services:
  wallabag:
    image: wallabag/wallabag:2.6.19
    restart: unless-stopped
    ports:
      - ${WEB_PORT}:80
    volumes:
      - ${DATA_DIR}/data:/var/www/wallabag/data
      - ${DATA_DIR}/images:/var/www/wallabag/web/assets/images
    environment:
      - SYMFONY__ENV__DOMAIN_NAME=${PUBLIC_URL}
`},
		App{ID: "linkding", Name: "Linkding", Category: "Productivity", Description: "Minimal bookmark manager with tags, search and browser extensions.", Icon: icon("linkding"), WebPort: "WEB_PORT",
			Vars: []AppVar{port("WEB_PORT", "9092"), path("DATA_DIR", "Data folder", "/srv/strata/apps/linkding"), {Key: "ADMIN_USER", Label: "Administrator name", Default: "admin", Type: "text"}, secret("ADMIN_PASSWORD", "Administrator password")},
			Compose: `services:
  linkding:
    image: sissbruecker/linkding:1.47.0
    restart: unless-stopped
    ports:
      - ${WEB_PORT}:9090
    volumes:
      - ${DATA_DIR}:/etc/linkding/data
    environment:
      - LD_SUPERUSER_NAME=${ADMIN_USER}
      - LD_SUPERUSER_PASSWORD=${ADMIN_PASSWORD}
`},
	)
}
