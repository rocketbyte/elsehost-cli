// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package detect

import (
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// serviceKind describes a supporting service that apps commonly need.
type serviceKind struct {
	// kind is the service kind, also used as its service name.
	kind string
	// title is the display name.
	title string
	// dependencies are dependency names (across languages) that use it.
	dependencies []string
	// envVars are the connection variables apps read, most common first.
	envVars []string
	// schemes are the connection URL schemes that identify it.
	schemes []string
	// defaults are the credentials used when the project doesn't set any.
	defaults credentials
}

// serviceKinds are the supported services.
var serviceKinds = []serviceKind{
	{
		kind:  "postgres",
		title: "PostgreSQL",
		dependencies: []string{
			"pg", "postgres", "pg-promise", "@neondatabase/serverless", "@vercel/postgres", "psycopg", "psycopg2",
			"psycopg2-binary", "asyncpg", "github.com/lib/pq", "github.com/jackc/pgx/v5", "github.com/jackc/pgx/v4",
			"tokio-postgres", "feature:postgres", "postgresql",
		},
		envVars:  []string{"DATABASE_URL", "POSTGRES_URL"},
		schemes:  []string{"postgres", "postgresql"},
		defaults: credentials{user: "app", password: "app", database: "app"},
	},
	{
		kind:         "mysql",
		title:        "MySQL",
		dependencies: []string{"mysql", "mysql2", "pymysql", "mysqlclient", "aiomysql", "github.com/go-sql-driver/mysql", "feature:mysql"},
		envVars:      []string{"DATABASE_URL", "MYSQL_URL"},
		schemes:      []string{"mysql", "mysql2"},
		defaults:     credentials{user: "app", password: "app", database: "app"},
	},
	{
		kind:  "redis",
		title: "Redis",
		dependencies: []string{
			"redis", "ioredis", "bullmq", "bull", "@upstash/redis", "celery", "rq", "sidekiq", "resque",
			"github.com/redis/go-redis/v9", "github.com/go-redis/redis/v8", "feature:redis",
		},
		envVars: []string{"REDIS_URL"},
		schemes: []string{"redis", "rediss"},
	},
	{
		kind:         "mongo",
		title:        "MongoDB",
		dependencies: []string{"mongodb", "mongoose", "pymongo", "motor", "mongoid", "go.mongodb.org/mongo-driver", "go.mongodb.org/mongo-driver/v2", "feature:mongodb"},
		envVars:      []string{"MONGODB_URI", "MONGO_URL", "MONGODB_URL", "DATABASE_URL"},
		schemes:      []string{"mongodb"},
		defaults:     credentials{user: "app", password: "app", database: "app"},
	},
}

// detectServices adds the supporting services that apps use, based on their
// dependencies and on connection URLs in their .env files.
func (d *detector) detectServices() {
	for _, kind := range serviceKinds {
		var users []string
		var reason string
		var envURL *url.URL
		var envVar, envFile string
		external := false
		// shared are the workspace dependencies on the service that no app
		// shows it uses.
		var shared []string
		for _, app := range d.report.Apps {
			// Look for a connection URL first: it says whether the service is
			// local (and should run alongside the app) or hosted elsewhere.
			for _, file := range uniqueDirs(join(app.Path, ".env"), ".env") {
				values := parseDotEnv(d.files.readString(file))
				for _, name := range kind.envVars {
					value := values[name]
					parsed, err := url.Parse(value)
					if value == "" || err != nil || !containsString(kind.schemes, strings.ToLower(parsed.Scheme)) {
						continue
					}
					if !isLocalHost(parsed.Hostname()) {
						external = true
						d.step(StepSkip, "%s: %s in %s points at %s, so no local %s is started.",
							app.Name, name, file, parsed.Hostname(), kind.title)
						continue
					}
					if envURL == nil {
						envURL, envVar, envFile = parsed, name, file
					}
					if !containsString(users, app.Name) {
						users = append(users, app.Name)
					}
				}
			}
			if external {
				continue
			}
			for _, dependency := range kind.dependencies {
				if app.dependencies[dependency] {
					// The workspace's dependencies don't show what this app
					// uses, so it must also read the connection variable
					// that would point it at the service: apps that get
					// their connection elsewhere (such as from a
					// configuration service) wouldn't use a local one.
					if app.sharedDependencies && !d.readsEnvironment(app.Path, kind.envVars) {
						if name := strings.TrimPrefix(dependency, "feature:"); !containsString(shared, name) {
							shared = append(shared, name)
						}
						continue
					}
					if !containsString(users, app.Name) {
						users = append(users, app.Name)
					}
					if reason == "" {
						reason = fmt.Sprintf("%s uses %q", app.Name, strings.TrimPrefix(dependency, "feature:"))
					}
					break
				}
			}
		}
		if !external && len(users) == 0 && len(shared) > 0 {
			note := fmt.Sprintf("The workspace depends on %s, but no app reads %s from its environment, so no %s is started. "+
				"If an app needs a local one, add a %s service to elsehost.yaml and set %s for that app",
				quoteJoin(shared), strings.Join(kind.envVars, " or "), kind.title, kind.kind, kind.envVars[0])
			d.report.Notes = append(d.report.Notes, note)
			d.step(StepSkip, "%s: the workspace depends on %s, but no app reads %s, so it isn't added.",
				kind.title, quoteJoin(shared), strings.Join(kind.envVars, " or "))
		}
		if external || len(users) == 0 {
			continue
		}
		sort.Strings(users)

		service := Service{
			Name:        kind.kind,
			Kind:        kind.kind,
			credentials: kind.defaults,
			overrides:   make(map[string]string),
		}
		if d.names[service.Name] {
			service.Name = kind.kind + "-db"
		}
		d.names[service.Name] = true

		// Point the apps' connection URL at the service. A URL from .env keeps
		// its credentials, database, and options, with only the host and port
		// replaced; container environment variables take precedence over .env
		// files in dotenv libraries, so the app's own files stay untouched.
		var connection *url.URL
		if envURL != nil {
			connection = envURL
			if user := envURL.User; user != nil {
				// Redis has no configurable user here, only a password.
				if kind.kind != "redis" && user.Username() != "" {
					service.credentials.user = user.Username()
				}
				if password, ok := user.Password(); ok {
					service.credentials.password = password
				}
			}
			if database := strings.Trim(envURL.Path, "/"); database != "" && kind.defaults.database != "" {
				service.credentials.database = database
			}
			service.Reason = fmt.Sprintf("%s in %s points at %s", envVar, envFile, connectionHost(envURL))
			d.step(StepFound, "%s: %s from %s, so %s runs alongside the apps (as %q).", kind.title, envVar, envFile, kind.title, service.Name)
		} else {
			connection = &url.URL{Scheme: kind.schemes[0], Path: "/" + service.credentials.database}
			if kind.defaults.user != "" {
				connection.User = url.UserPassword(service.credentials.user, service.credentials.password)
			}
			if kind.kind == "mongo" {
				connection.RawQuery = "authSource=admin"
			}
			if kind.kind == "redis" {
				connection.Path = ""
			}
			envVar = kind.envVars[0]
			service.Reason = reason
			d.step(StepFound, "%s: %s, so %s runs alongside the apps (as %q).", kind.title, reason, kind.title, service.Name)
		}
		connection.Host = service.Name + ":" + defaultServicePort(kind.kind)
		service.overrides[envVar] = connection.String()
		service.EnvVars = []string{envVar}
		if envURL == nil {
			d.step(StepInfo, "Apps get %s pointing at %q (development credentials, reachable only by this project's containers).", envVar, service.Name)
		} else {
			d.step(StepInfo, "Apps get %s with the host changed to %q; .env files aren't modified.", envVar, service.Name)
		}

		// Only the apps that use the service depend on it.
		for i := range d.report.Apps {
			if containsString(users, d.report.Apps[i].Name) {
				d.report.Apps[i].Uses = append(d.report.Apps[i].Uses, service.Name)
			}
		}
		d.report.Services = append(d.report.Services, service)
	}
}

// defaultServicePort returns a service kind's standard port.
func defaultServicePort(kind string) string {
	switch kind {
	case "postgres":
		return "5432"
	case "mysql":
		return "3306"
	case "redis":
		return "6379"
	case "mongo":
		return "27017"
	}
	return ""
}

// connectionHost describes a URL's host without its credentials.
func connectionHost(u *url.URL) string {
	return u.Host
}

// isLocalHost indicates whether a host refers to the developer's own computer.
func isLocalHost(host string) bool {
	switch strings.ToLower(host) {
	case "localhost", "127.0.0.1", "::1", "0.0.0.0", "host.docker.internal", "":
		return true
	}
	return false
}

// containsString indicates whether a slice contains a string.
func containsString(items []string, value string) bool {
	for _, item := range items {
		if item == value {
			return true
		}
	}
	return false
}

// parseDotEnv parses a .env file. It supports comments, "export" prefixes,
// and single- or double-quoted values, which covers what dotenv libraries
// accept in practice. Variable references are left as they are.
func parseDotEnv(content string) map[string]string {
	values := make(map[string]string)
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		key, value, ok := strings.Cut(line, "=")
		key = strings.TrimSpace(key)
		if !ok || !envNamePattern.MatchString(key) {
			continue
		}
		value = strings.TrimSpace(value)
		if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') {
			if end := strings.IndexByte(value[1:], value[0]); end >= 0 {
				value = value[1 : end+1]
			}
		} else if i := strings.Index(value, " #"); i >= 0 {
			value = strings.TrimSpace(value[:i])
		}
		values[key] = value
	}
	return values
}

// sourceExtensions are the files searched for environment variable reads.
var sourceExtensions = map[string]bool{".ts": true, ".tsx": true, ".js": true, ".jsx": true, ".mjs": true, ".cjs": true}

// sourceSkipDirs are folders that hold no app source.
var sourceSkipDirs = map[string]bool{"node_modules": true, "dist": true, "build": true, ".next": true, "coverage": true, ".nx": true, "out": true}

// maxSourceFiles limits the search in one app.
const maxSourceFiles = 3000

// readsEnvironment reports whether an app's own source reads one of the
// variables from its environment (process.env.NAME, process.env["NAME"],
// or a key in the app's .env file).
func (d *detector) readsEnvironment(dir string, names []string) bool {
	values := parseDotEnv(d.files.readString(join(dir, ".env")))
	var patterns []string
	for _, name := range names {
		if _, ok := values[name]; ok {
			return true
		}
		patterns = append(patterns, `process\.env\.`+name+`\b`, `process\.env\[\s*['"`+"`"+`]`+name+`['"`+"`"+`]`)
	}
	pattern := regexp.MustCompile(strings.Join(patterns, "|"))
	root, ok := d.files.resolve(dir)
	if !ok {
		return false
	}
	found, count := false, 0
	_ = filepath.WalkDir(root, func(file string, entry fs.DirEntry, err error) error {
		if err != nil || found {
			return filepath.SkipDir
		}
		if entry.IsDir() {
			if file != root && (sourceSkipDirs[entry.Name()] || strings.HasPrefix(entry.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !sourceExtensions[filepath.Ext(file)] {
			return nil
		}
		if count++; count > maxSourceFiles {
			return filepath.SkipAll
		}
		if info, err := entry.Info(); err != nil || info.Size() > 1<<20 {
			return nil
		}
		if content, err := os.ReadFile(file); err == nil && pattern.Match(content) {
			found = true
			return filepath.SkipAll
		}
		return nil
	})
	return found
}

// quoteJoin lists names in quotes.
func quoteJoin(names []string) string {
	quoted := make([]string, len(names))
	for i, name := range names {
		quoted[i] = strconv.Quote(name)
	}
	return strings.Join(quoted, " and ")
}
