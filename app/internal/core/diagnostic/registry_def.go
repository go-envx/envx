package diagnostic

import "github.com/go-envx/envx/v3/app/internal/lib/severity"

// definitions lists every reportable diagnostic code and its default severity.
// Keep these definitions consistent with the codes in registry.go.
var definitions = []Definition{
	{
		Code:    SecretIsNotEncrypted,
		Level:   severity.Error,
		Summary: "a stored value left unencrypted",
	},
	{
		Code:    AlgorithmUnsupported,
		Level:   severity.Error,
		Summary: "a public key or value using an unsupported or incompatible algorithm",
	},
	{
		Code:    AlgorithmMismatch,
		Level:   severity.None,
		Summary: "a public key or stored value using a non-configured algorithm",
	},
	{
		Code:    SecretKeypairMismatch,
		Level:   severity.Error,
		Summary: "a stored value encrypted for a different keypair than its group's",
	},
	{
		Code:    SecretIsNotReferenced,
		Level:   severity.Error,
		Summary: "a stored value no environment references",
	},
	{
		Code:    PublicKeyIsMissing,
		Level:   severity.Error,
		Summary: "a group with stored secrets but no public key",
	},
	{
		Code:    PrivateKeyIsInvalid,
		Level:   severity.Error,
		Summary: "a group whose private key is malformed or mismatched",
	},
	{
		Code:    PrivateKeyIsUnavailable,
		Level:   severity.Warn,
		Summary: "a group with no private key available in this context",
	},
	{
		Code:    SecretReferenceNotFound,
		Level:   severity.Error,
		Summary: "a reference to a value absent from the store",
	},
	{
		Code:    InvalidSecretReference,
		Level:   severity.Error,
		Summary: "a malformed secret reference or an unknown provider",
	},
	{
		Code:    SecretReferenceIsUnresolved,
		Level:   severity.Error,
		Summary: "a reference that passed every store check yet failed to decrypt",
	},
	{
		Code:    CircularVariableReference,
		Level:   severity.Error,
		Summary: "a variable substitution cycle",
	},
	{
		Code:    UnresolvedVariableReference,
		Level:   severity.Error,
		Summary: "a substitution of an undefined variable",
	},
	{
		Code:    MissingRequiredVariable,
		Level:   severity.Error,
		Summary: "a required variable that is unset or blank",
	},
	{
		Code:    InvalidVariableValue,
		Level:   severity.Error,
		Summary: "a variable value that violates its declared schema",
	},
	{
		Code:    NamespaceKeyConflict,
		Level:   severity.Error,
		Summary: "a variable key declared in multiple included namespaces",
	},
	{
		Code:    InvalidExternalReference,
		Level:   severity.Error,
		Summary: "a malformed reference for an enabled external provider",
	},
	{
		Code:    ExternalProviderNotEnabled,
		Level:   severity.Error,
		Summary: "a reference to an undeclared external provider",
	},
	{
		Code:    ExternalProviderUnavailable,
		Level:   severity.Error,
		Summary: "a declared external provider that cannot be used",
	},
	{
		Code:    ExternalReferenceUnresolved,
		Level:   severity.Error,
		Summary: "an external reference the provider could not resolve",
	},
}
