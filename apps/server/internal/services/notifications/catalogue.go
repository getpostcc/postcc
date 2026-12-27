package notifications

// TopicDefinition is the backend-owned behavioral projection consumed by the
// notification preferences interface. Presentation copy and icons remain
// localized in clients through PresentationKey.
type TopicDefinition struct {
	ID                string            `json:"id"`
	Group             string            `json:"group"`
	PresentationKey   string            `json:"presentation_key"`
	CriticalInApp     bool              `json:"critical_in_app"`
	Transactional     bool              `json:"transactional"`
	InAppMutable      bool              `json:"in_app_mutable"`
	EmailMutable      bool              `json:"email_mutable"`
	MuteApplies       bool              `json:"mute_applies"`
	EmailFrequencies  []EmailFrequency  `json:"email_frequencies"`
	DefaultPreference ChannelPreference `json:"default_preference"`
}

type topicPolicy struct {
	definition  TopicDefinition
	materialize func(semanticOutcome) (createInput, error)
}

type inAppPolicy int

const (
	inAppOptIn inAppPolicy = iota
	inAppDefaultOn
	inAppRequired
)

var topicCatalogue = []topicPolicy{
	newOptionalTopic(TypePostReview, "publishing", inAppDefaultOn, EmailFrequencyImmediate, materializePostReview),
	newOptionalTopic(TypePostPublished, "publishing", inAppOptIn, EmailFrequencyOff, materializePublicationOutcome),
	newOptionalTopic(TypePublishFailed, "publishing", inAppRequired, EmailFrequencyImmediate, materializePublicationOutcome),
	// PostCC: an account that stopped working is emailed at once; upstream leaves that email off.
	newOptionalTopic(TypeAccountNeedsAttention, "publishing", inAppRequired, EmailFrequencyImmediate, materializeAccountAttentionOutcome),
	newOptionalTopic(TypeAllowanceLow, "publishing", inAppDefaultOn, EmailFrequencyImmediate, materializeAllowanceLowOutcome),
	newInAppOnlyTopic(TypeWeekUnplanned, "publishing", materializeWeekUnplannedOutcome),
	newOptionalTopic(TypeWorkflowApproval, "publishing", inAppDefaultOn, EmailFrequencyOff, materializeWorkflowApproval),
	newOptionalTopic(TypeNewEngagement, "conversations", inAppDefaultOn, EmailFrequencyOff, materializeEngagementOutcome),
	newOptionalTopic(TypeNewMessage, "conversations", inAppDefaultOn, EmailFrequencyOff, materializeMessageOutcome),
	newOptionalTopic(TypeReplyFailed, "conversations", inAppRequired, EmailFrequencyImmediate, materializeReplyFailedOutcome),
	newTransactionalTopic(TypeWorkspaceInvite, "workspace", materializeWorkspaceInvitationOutcome),
	newTransactionalTopic(TypeOwnershipTransfer, "account", materializeOwnershipTransferOutcome),
	newTransactionalTopic(TypeSecurityAction, "account", materializeRequiredAccountOutcome),
	newTransactionalTopic(TypeAccessChanged, "account", materializeRequiredAccountOutcome),
	newTransactionalTopic(TypeCriticalBilling, "account", materializeRequiredAccountOutcome),
}

// pushDefault turns pushes on for what a person waits to hear about: a post
// went out or did not, an account stopped working, somebody answered. Every
// other topic can be turned on.
func pushDefault(id string) *bool {
	on := id == TypePostPublished || id == TypePublishFailed || id == TypeAccountNeedsAttention || id == TypeNewEngagement
	return &on
}

func newOptionalTopic(id, group string, inApp inAppPolicy, defaultEmail EmailFrequency, materialize func(semanticOutcome) (createInput, error)) topicPolicy {
	return topicPolicy{materialize: materialize, definition: TopicDefinition{
		ID: id, Group: group, PresentationKey: "notifications.event." + id,
		CriticalInApp: inApp == inAppRequired, InAppMutable: inApp != inAppRequired, EmailMutable: true, MuteApplies: true,
		EmailFrequencies:  []EmailFrequency{EmailFrequencyOff, EmailFrequencyImmediate, EmailFrequencyDaily},
		DefaultPreference: ChannelPreference{InApp: inApp != inAppOptIn, EmailFrequency: defaultEmail, Push: pushDefault(id)},
	}}
}

// newInAppOnlyTopic is a reminder that shows in the app, can be turned off
// there, and is never emailed.
func newInAppOnlyTopic(id, group string, materialize func(semanticOutcome) (createInput, error)) topicPolicy {
	return topicPolicy{materialize: materialize, definition: TopicDefinition{
		ID: id, Group: group, PresentationKey: "notifications.event." + id,
		InAppMutable: true, EmailMutable: false, MuteApplies: true,
		EmailFrequencies:  []EmailFrequency{EmailFrequencyOff},
		DefaultPreference: ChannelPreference{InApp: true, EmailFrequency: EmailFrequencyOff, Push: pushDefault(id)},
	}}
}

func newTransactionalTopic(id, group string, materialize func(semanticOutcome) (createInput, error)) topicPolicy {
	return topicPolicy{materialize: materialize, definition: TopicDefinition{
		ID: id, Group: group, PresentationKey: "notifications.event." + id,
		CriticalInApp: true, Transactional: true, InAppMutable: false, EmailMutable: false,
		MuteApplies: false, EmailFrequencies: []EmailFrequency{EmailFrequencyImmediate},
		DefaultPreference: ChannelPreference{InApp: true, EmailFrequency: EmailFrequencyImmediate, Push: pushDefault(id)},
	}}
}

func topicPolicyFor(id string) (topicPolicy, bool) {
	for _, policy := range topicCatalogue {
		if policy.definition.ID == id {
			return policy, true
		}
	}
	return topicPolicy{}, false
}

// TopicDefinitions returns a detached, stable-order copy of the authoritative
// catalogue so callers cannot mutate notification policy.
func TopicDefinitions() []TopicDefinition {
	definitions := make([]TopicDefinition, 0, len(topicCatalogue))
	for _, policy := range topicCatalogue {
		definition := policy.definition
		definition.EmailFrequencies = append([]EmailFrequency(nil), definition.EmailFrequencies...)
		definition.DefaultPreference.Push = pushDefault(definition.ID)
		definitions = append(definitions, definition)
	}
	return definitions
}
