package applications

import (
	"net/url"
	"regexp"
	"strings"
)

// trackingParams are query parameters that say how a link was shared, not which job it is.
var trackingParams = map[string]bool{
	"gclid": true, "fbclid": true, "msclkid": true,
	"trk": true, "trackingid": true, "refid": true,
	"gh_src": true, "lever-source": true, "lever-origin": true,
	"source": true, "src": true,
}

// linkedInJobID matches /jobs/view/123 and /jobs/view/some-title-at-acme-123.
var linkedInJobID = regexp.MustCompile(`^/jobs/view/(?:.*-)?(\d+)$`)

// greenhouseJob matches a Greenhouse job page, /acme/jobs/123.
var greenhouseJob = regexp.MustCompile(`^/[^/]+/jobs/\d+$`)

// leverAshbyJob matches a Lever or Ashby posting, /acme/<id>, with an optional
// trailing /apply or /application page that is the same job.
var leverAshbyJob = regexp.MustCompile(`^(/[^/]+/[^/]+)(?:/(?:apply|application))?$`)

// CanonicalJobURL reduces a job posting link to one form, so the same posting shared
// with different tracking parameters, a trailing slash, "www." or a fragment is still
// detected as a duplicate. A value that is not an absolute http(s) URL is returned
// unchanged, for validation to reject.
func CanonicalJobURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return raw
	}
	host := strings.TrimPrefix(strings.ToLower(u.Host), "www.")
	path := strings.TrimRight(u.Path, "/")
	query := u.Query()

	switch {
	case host == "linkedin.com" || strings.HasSuffix(host, ".linkedin.com"):
		if id := linkedInID(path, query); id != "" {
			return "https://linkedin.com/jobs/view/" + id
		}
	case host == "indeed.com" || strings.HasSuffix(host, ".indeed.com"):
		if jk := firstNonEmpty(query.Get("jk"), query.Get("vjk")); jk != "" {
			return "https://" + host + "/viewjob?jk=" + url.QueryEscape(jk)
		}
	case host == "greenhouse.io" || strings.HasSuffix(host, ".greenhouse.io"):
		// job-boards.greenhouse.io is the newer name of boards.greenhouse.io.
		host = strings.TrimPrefix(host, "job-")
		if path == "/embed/job_app" && query.Get("for") != "" && query.Get("token") != "" {
			return "https://" + host + "/" + url.PathEscape(query.Get("for")) + "/jobs/" + url.PathEscape(query.Get("token"))
		}
		if greenhouseJob.MatchString(path) {
			return "https://" + host + path
		}
	case host == "jobs.lever.co" || host == "jobs.eu.lever.co" || host == "jobs.ashbyhq.com":
		if m := leverAshbyJob.FindStringSubmatch(path); m != nil {
			return "https://" + host + m[1]
		}
	case host == "dice.com" && strings.HasPrefix(path, "/job-detail/"):
		// Dice's query parameters describe the search the link came from.
		return "https://dice.com" + path
	}

	for key := range query {
		lower := strings.ToLower(key)
		if trackingParams[lower] || strings.HasPrefix(lower, "utm_") {
			query.Del(key)
		}
	}
	canonical := url.URL{Scheme: "https", Host: host, Path: path, RawQuery: query.Encode()}
	return canonical.String()
}

// linkedInID finds the job ID in a job page path or in the currentJobId parameter of a search page.
func linkedInID(path string, query url.Values) string {
	if m := linkedInJobID.FindStringSubmatch(path); m != nil {
		return m[1]
	}
	return query.Get("currentJobId")
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
