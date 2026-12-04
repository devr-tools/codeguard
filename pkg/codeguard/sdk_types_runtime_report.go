package codeguard

import "github.com/devr-tools/codeguard/internal/codeguard/core"

type (
	Report                      = core.Report
	Artifact                    = core.Artifact
	SupplyChainArtifact         = core.SupplyChainArtifact
	SupplyChainManifest         = core.SupplyChainManifest
	SupplyChainDependency       = core.SupplyChainDependency
	SupplyChainLicenseCandidate = core.SupplyChainLicenseCandidate
	SlopScoreArtifact           = core.SlopScoreArtifact
	SlopScoreComponent          = core.SlopScoreComponent
	ChangeRiskArtifact          = core.ChangeRiskArtifact
	ChangeRiskComponent         = core.ChangeRiskComponent
	FileRiskArtifact            = core.FileRiskArtifact
	FileRiskEntry               = core.FileRiskEntry
	FileRiskComponent           = core.FileRiskComponent
	PRHotspotsArtifact          = core.PRHotspotsArtifact
	PRSummaryArtifact           = core.PRSummaryArtifact
	PRSummaryMetric             = core.PRSummaryMetric
	PRSummaryComponent          = core.PRSummaryComponent
	SlopHistoryEntry            = core.SlopHistoryEntry
	PerformanceScoreArtifact    = core.PerformanceScoreArtifact
	PerformanceHistoryEntry     = core.PerformanceHistoryEntry
	RuleStatsArtifact           = core.RuleStatsArtifact
	RuleStatsEntry              = core.RuleStatsEntry
	RuleStatsHistoryEntry       = core.RuleStatsHistoryEntry
	WaiverAuditArtifact         = core.WaiverAuditArtifact
	WaiverAuditEntry            = core.WaiverAuditEntry
	WaiverAuditHistoryEntry     = core.WaiverAuditHistoryEntry
	AIAnalysisArtifact          = core.AIAnalysisArtifact
	AIAnalysisVerdict           = core.AIAnalysisVerdict
	AIFixArtifact               = core.AIFixArtifact
	SectionResult               = core.SectionResult
	Finding                     = core.Finding
	Suppression                 = core.Suppression

	ChangeImpactArtifact = core.ChangeImpactArtifact
	ChangeImpactEntry    = core.ChangeImpactEntry

	RepoLegibilityArtifact  = core.RepoLegibilityArtifact
	RepoLegibilityComponent = core.RepoLegibilityComponent

	ScanTimingsArtifact = core.ScanTimingsArtifact
	ScanTimingEntry     = core.ScanTimingEntry
)

// ReportArtifactKindScanTimings is the kind (and id) of the artifact a scan run
// with ScanOptions.Timings adds to its report.
const ReportArtifactKindScanTimings = core.ReportArtifactKindScanTimings
