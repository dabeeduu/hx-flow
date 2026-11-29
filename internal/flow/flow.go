package flow

type Symbol struct {
	ID        string
	Name      string
	File      string
	StartLine int
	EndLine   int
}

type DispatchKind string

const (
	DispatchStatic    DispatchKind = "static"
	DispatchInterface DispatchKind = "interface"
	DispatchDynamic   DispatchKind = "dynamic"
	DispatchValue     DispatchKind = "value"
)

type ResolutionStatus string

const (
	Resolved   ResolutionStatus = "resolved"
	Candidates ResolutionStatus = "candidates"
	Unresolved ResolutionStatus = "unresolved"
)

type CallSite struct {
	CallerID         string
	Expr             string
	File             string
	Line             int
	DispatchKind     DispatchKind
	ResolutionStatus ResolutionStatus
	Targets          []Symbol
}

type Reference struct {
	From   Symbol
	File   string
	Line   int
	Expr   string
	Kind   DispatchKind
	Status ResolutionStatus
}

type Location struct {
	File string
	Line int
}
