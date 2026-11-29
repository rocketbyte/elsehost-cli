// Copyright (c) 2026 RocketByte. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package detect

import (
	"fmt"
	"net/url"
	"sort"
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
