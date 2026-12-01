package approvals

// Render and RenderExactScopes let the tests of the screens pass the width, which
// Consenter takes from the terminal that it writes to.
var (
	Render            = render
	RenderExactScopes = renderExactScopes
)
