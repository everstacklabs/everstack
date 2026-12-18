package usage

import (
	"math/big"
	"slices"

	"github.com/everstacklabs/everstack/internal/hosting/pricing"
)

// The tree is built in stable report order. Ties therefore break by scoped
// ID even when Postgres returns inputs in a different order.
type estimate struct {
	total    big.Rat
	children []*estimate
	last     string
	line     *Row
}

func (e *estimate) child(id string) *estimate {
	if e.last != id || len(e.children) == 0 {
		e.children = append(e.children, &estimate{})
		e.last = id
	}
	return e.children[len(e.children)-1]
}

func valueRows(rows []Row, books map[string]*pricing.Book) {
	type group struct{ project, month string }
	groups := make(map[group]*estimate)
	for i := range rows {
		r := &rows[i]
		if r.Pricing == nil {
			continue
		}
		m := pricing.Measurement{Unit: r.Unit}
		switch r.Metric {
		case "compute":
			m.RateKey = "compute." + r.Dimension
			if s := shape(r.Dimension); s != nil {
				m.RateKey = "compute.formula"
				m.VerifiedShape = s
			}
		case "build":
			m.RateKey = "build.minute"
		default:
			// CPU, RAM and running copies only explain the first row.
			// Never include a sandbox amount in the tentative total.
			continue
		}
		m.Quantity, _ = new(big.Int).SetString(r.Quantity, 10)
		v := books[r.UsageMonth].Value(m)
		if v == nil {
			continue
		}
		key := group{r.ProjectID, r.UsageMonth}
		project := groups[key]
		if project == nil {
			project = &estimate{}
			groups[key] = project
		}
		env := project.child(r.EnvironmentID)
		component := env.child(r.ComponentID)
		for _, node := range []*estimate{project, env, component} {
			node.total.Add(&node.total, v)
		}
		component.children = append(component.children, &estimate{total: *v, line: r})
	}
	for _, g := range groups {
		// Nearest micro, half away from zero, with no float conversion.
		n := new(big.Int).Abs(g.total.Num())
		n.Lsh(n, 1).Add(n, g.total.Denom()).Quo(n, g.total.Denom()).Rsh(n, 1)
		if g.total.Sign() < 0 {
			n.Neg(n)
		}
		g.assign(n)
	}
}

// Allocate in the direction of the subtotal so a signed reversal undoes the
// same tie-breaks. Floor leaves at most one residual micro per child.
func (e *estimate) assign(target *big.Int) {
	if e.line != nil {
		v := target.String()
		e.line.EstimateMicros = &v
		return
	}
	type fraction struct {
		child     *estimate
		whole     *big.Int
		remainder *big.Rat
	}
	parts := make([]fraction, 0, len(e.children))
	left := new(big.Int).Set(target)
	sign := e.total.Sign()
	for _, child := range e.children {
		if sign != 0 {
			break
		}
		sign = child.total.Sign()
	}
	if sign < 0 {
		left.Neg(left)
	}
	for _, child := range e.children {
		num := child.total.Num()
		if sign < 0 {
			num = new(big.Int).Neg(num)
		}
		n, r := new(big.Int).DivMod(num, child.total.Denom(), new(big.Int))
		left.Sub(left, n)
		parts = append(parts, fraction{child, n, new(big.Rat).SetFrac(r, child.total.Denom())})
	}
	slices.SortStableFunc(parts, func(a, b fraction) int { return b.remainder.Cmp(a.remainder) })
	for i, part := range parts {
		if int64(i) < left.Int64() {
			part.whole.Add(part.whole, big.NewInt(1))
		}
		if sign < 0 {
			part.whole.Neg(part.whole)
		}
		part.child.assign(part.whole)
	}
}
