package commands

import laravel "go.laravel.com"

var All = []laravel.Command{
	&IssueToken{},
	&Demo{},
	&LoadtestLocation{},
	&LoadtestContention{},
	&BenchGeo{},
	&MatchingCompare{},
	&ReportDispatch{},
	&ChaosVerify{},
}
