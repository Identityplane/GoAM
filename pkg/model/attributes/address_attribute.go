package attributes

// AddressAttributeValue is the structured address defined by OpenID Connect Core 5.1.1.
type AddressAttributeValue struct {
	Formatted     string `json:"formatted,omitempty"`
	StreetAddress string `json:"street_address,omitempty"`
	Locality      string `json:"locality,omitempty"`
	Region        string `json:"region,omitempty"`
	PostalCode    string `json:"postal_code,omitempty"`
	Country       string `json:"country,omitempty"`
}

func (*AddressAttributeValue) GetIndex() string       { return "" }
func (*AddressAttributeValue) IndexIsSensitive() bool { return true }
