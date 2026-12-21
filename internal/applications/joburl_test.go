package applications

import "testing"

func TestCanonicalJobURL(t *testing.T) {
	cases := map[string]struct{ in, want string }{
		"linkedin tracking params": {
			"https://www.linkedin.com/jobs/view/4012345678/?refId=abc&trackingId=xyz&trk=public_jobs",
			"https://linkedin.com/jobs/view/4012345678",
		},
		"linkedin slug path": {
			"https://in.linkedin.com/jobs/view/senior-go-engineer-at-acme-4012345678",
			"https://linkedin.com/jobs/view/4012345678",
		},
		"linkedin search page with currentJobId": {
			"https://www.linkedin.com/jobs/search/?currentJobId=4012345678&keywords=go",
			"https://linkedin.com/jobs/view/4012345678",
		},
		"indeed click link": {
			"https://www.indeed.com/rc/clk?jk=a1b2c3&from=serp&vjs=3",
			"https://indeed.com/viewjob?jk=a1b2c3",
		},
		"indeed search page with vjk": {
			"https://uk.indeed.com/jobs?q=go&vjk=a1b2c3",
			"https://uk.indeed.com/viewjob?jk=a1b2c3",
		},
		"generic: http, www, case, fragment, trailing slash, utm": {
			"http://WWW.Acme.example/Careers/42/?utm_source=x&UTM_Medium=y#apply",
			"https://acme.example/Careers/42",
		},
		"generic: identifying params kept and sorted": {
			"https://acme.example/careers?id=42&gh_jid=7&gh_src=abc",
			"https://acme.example/careers?gh_jid=7&id=42",
		},
		"already canonical": {
			"https://boards.greenhouse.io/acme/jobs/123",
			"https://boards.greenhouse.io/acme/jobs/123",
		},
		"greenhouse job-boards host and params": {
			"https://job-boards.greenhouse.io/acme/jobs/123?gh_src=li&t=abc",
			"https://boards.greenhouse.io/acme/jobs/123",
		},
		"greenhouse eu host": {
			"https://job-boards.eu.greenhouse.io/acme/jobs/123/",
			"https://boards.eu.greenhouse.io/acme/jobs/123",
		},
		"greenhouse embed": {
			"https://boards.greenhouse.io/embed/job_app?for=acme&token=123&gh_src=x",
			"https://boards.greenhouse.io/acme/jobs/123",
		},
		"greenhouse board page keeps generic handling": {
			"https://boards.greenhouse.io/acme?utm_source=x&dept=eng",
			"https://boards.greenhouse.io/acme?dept=eng",
		},
		"lever apply page and params": {
			"https://jobs.lever.co/acme/0f1e2d3c-aaaa-bbbb-cccc-1234567890ab/apply?lever-source=LinkedIn&ref=x",
			"https://jobs.lever.co/acme/0f1e2d3c-aaaa-bbbb-cccc-1234567890ab",
		},
		"ashby application page": {
			"https://jobs.ashbyhq.com/acme/0f1e2d3c-aaaa-bbbb-cccc-1234567890ab/application?utm_source=x",
			"https://jobs.ashbyhq.com/acme/0f1e2d3c-aaaa-bbbb-cccc-1234567890ab",
		},
		"dice search params": {
			"https://www.dice.com/job-detail/0f1e2d3c-aaaa-bbbb-cccc-1234567890ab?searchlink=search%2F&searchId=42",
			"https://dice.com/job-detail/0f1e2d3c-aaaa-bbbb-cccc-1234567890ab",
		},
		"lever board page keeps generic handling": {
			"https://jobs.lever.co/acme?team=eng&lever-source=x",
			"https://jobs.lever.co/acme?team=eng",
		},
		"lookalike host is not lever": {
			"https://jobs.clever.co/acme/42/apply?ref=x",
			"https://jobs.clever.co/acme/42/apply?ref=x",
		},
		"not a URL is unchanged": {"not-a-url", "not-a-url"},
		"empty is unchanged":     {"", ""},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if got := CanonicalJobURL(c.in); got != c.want {
				t.Errorf("CanonicalJobURL(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}
