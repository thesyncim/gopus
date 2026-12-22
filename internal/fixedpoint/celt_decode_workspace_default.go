//go:build gopus_fixed_point && !gopus_qext

package fixedpoint

type celtDecodeWorkspaceQEXT struct{}

func qextWorkspaceLen(celtDecodeGeometry) int { return 0 }

func (w *CELTDecodeWorkspace) carveQEXT(celtDecodeGeometry) {}
