package graph

// NewFromSnapshot returns a Graph over snap's own schema that holds snap's contents, so a later [Graph.Add]
// resolves against them. It panics on a zero snap.
func NewFromSnapshot(snap Snapshot) *Graph {
	if snap.IsZero() {
		panic("graph.NewFromSnapshot: zero Snapshot")
	}
	g := New(snap.schema)
	g.importSnapshot(snap)
	return g
}

// importSnapshot installs clones of snap's records into g, a new Graph. A snapshot holds the package doc's
// "Structural facts", so it judges nothing.
func (g *Graph) importSnapshot(snap Snapshot) {
	g.mu.Lock()
	defer g.mu.Unlock()

	cloneMap := make(map[Instance]Instance)
	imported := 0
	for _, typeID := range snap.Types() {
		if g.instances[typeID] == nil {
			g.instances[typeID] = make(map[string]Instance)
		}
		for inst := range snap.InstancesOf(typeID) {
			cloned := cloneInstance(inst, cloneMap)
			g.instances[typeID][cloned.PrimaryKey().String()] = cloned
			imported++
		}
	}

	// An import of no instance brings no unproven data. A snapshot with no claim makes the Values claim
	// false.
	if imported > 0 {
		att := snap.Attestation()
		g.attestValues = g.attestValues && att != nil && att.Values
	}

	for edge := range snap.Edges() {
		g.installEdge(newEdge(edge.Relation(), cloneMap[edge.Source()], cloneMap[edge.Target()], edge.Properties()))
	}
	for _, unres := range snap.unresolved {
		g.installPending(cloneMap[unres.source], unres)
	}
	for dup := range snap.Duplicates() {
		// The conflict is a root, which the loop above cloned.
		g.duplicates = append(g.duplicates, newDuplicate(cloneInstance(dup.instance, cloneMap), cloneMap[dup.conflict]))
	}
}

// installPending installs u, an unresolved record of source.
func (g *Graph) installPending(source Instance, u UnresolvedEdge) {
	typ, _ := g.schema.TypeByID(source.typeID)
	rel, _ := typ.Relation(u.relation)
	g.installPendingEdge(&pendingEdge{
		source:       source,
		relation:     u.relation,
		jsonField:    rel.FieldName(),
		targetType:   rel.TargetID(),
		targetKey:    u.targetKey,
		properties:   u.properties,
		isRequired:   !rel.IsOptional(),
		reasonDetail: u.reason,
	})
}
