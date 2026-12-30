package service

import (
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Identityplane/GoAM/pkg/model"
	services_interface "github.com/Identityplane/GoAM/pkg/services"
)

// UserClaimsService handles User Claims related operations
type UserClaimsService struct {
}

// NewOAuth2Service creates a new OAuth2Service instance
func NewUserClaimsService() services_interface.UserClaimsService {
	return &UserClaimsService{}
}

func (s *UserClaimsService) GetUserClaims(user model.User, scope string, oauth2Session *model.Oauth2Session) (map[string]interface{}, error) {

	// If userid is empty we return an error. This might be the case if a client uses the client_credentials grant and then accesses the userinfo endpoint
	if user.ID == "" {
		return nil, fmt.Errorf("internal server error. User ID is empty")
	}

	// now we map the user attributes into claims
	// we need to check the sesssion scopes and map the attributes accordingly
	claims := make(map[string]interface{})
	scopes := strings.Split(scope, " ")

	// We always return the sub claim
	claims["sub"] = user.ID

	if oauth2Session != nil && !oauth2Session.AuthTime.IsZero() {
		claims["auth_time"] = oauth2Session.AuthTime.Unix()
	}

	if slices.Contains(scopes, "email") {
		setEmailClaimsForUser(user, claims)
	}

	if slices.Contains(scopes, "profile") {
		setProfileClaimsForUser(user, claims)
	}

	if slices.Contains(scopes, "phone") {
		if phone, _, err := model.GetAttribute[model.PhoneAttributeValue](&user, model.AttributeTypePhone); err == nil && phone != nil && phone.Phone != "" {
			claims["phone_number"] = phone.Phone
			claims["phone_number_verified"] = phone.Verified
		}
	}
	if slices.Contains(scopes, "address") {
		if addr, _, err := model.GetAttribute[model.AddressAttributeValue](&user, model.AttributeTypeAddress); err == nil && addr != nil {
			claims["address"] = addr
		}
	}
	return claims, nil
}

func setEmailClaimsForUser(user model.User, claims map[string]interface{}) {

	email, _, err := model.GetAttribute[model.EmailAttributeValue](&user, model.AttributeTypeEmail)
	if err != nil {
		return
	}

	if email != nil {
		claims["email"] = email.Email
		claims["email_verified"] = email.Verified
	} else {
		claims["email"] = ""
		claims["email_verified"] = false
	}
}

func setProfileClaimsForUser(user model.User, claims map[string]interface{}) {
	profile, _, err := model.GetAttribute[model.UsernameAttributeValue](&user, model.AttributeTypeUsername)
	if err != nil {
		return
	}

	if profile != nil {
		if profile.Website != "" {
			claims["website"] = profile.Website
		}
		if profile.Zoneinfo != "" {
			claims["zoneinfo"] = profile.Zoneinfo
		}
		if profile.Birthdate != "" {
			claims["birthdate"] = profile.Birthdate
		}
		if profile.Gender != "" {
			claims["gender"] = profile.Gender
		}
		if profile.Profile != "" {
			claims["profile"] = profile.Profile
		}
		if profile.PreferredUsername != "" {
			claims["preferred_username"] = profile.PreferredUsername
		}
		if profile.GivenName != "" {
			claims["given_name"] = profile.GivenName
		}
		if profile.MiddleName != "" {
			claims["middle_name"] = profile.MiddleName
		}
		if profile.Locale != "" {
			claims["locale"] = profile.Locale
		}
		if profile.Picture != "" {
			claims["picture"] = profile.Picture
		}
		if profile.UpdatedAt != "" {
			if stamp, err := time.Parse(time.RFC3339, profile.UpdatedAt); err == nil {
				claims["updated_at"] = stamp.Unix()
			} else if unix, err := strconv.ParseInt(profile.UpdatedAt, 10, 64); err == nil {
				claims["updated_at"] = unix
			}
		}
		if profile.Name != "" {
			claims["name"] = profile.Name
		}
		if profile.Nickname != "" {
			claims["nickname"] = profile.Nickname
		}
		if profile.FamilyName != "" {
			claims["family_name"] = profile.FamilyName
		}
	}
}

func claimMatches(req *model.ClaimRequest, value any) bool {
	if req == nil {
		return true
	}
	if req.Value != nil {
		return reflect.DeepEqual(req.Value, value)
	}
	if req.Values != nil {
		return slices.ContainsFunc(req.Values, func(v any) bool { return reflect.DeepEqual(v, value) })
	}
	return true
}

// Release each requested claim only to its intended destination. A claims request
// cannot grant itself a scope or bypass a client's consent policy.
func selectClaims(requested map[string]*model.ClaimRequest, granted, available map[string]any, app *model.Application) map[string]any {
	result := map[string]any{}
	for name, req := range requested {
		value, ok := granted[name]
		if !ok && !app.ConsentRequired && app.Settings != nil && app.Settings.OAuth2Settings != nil && slices.Contains(app.Settings.OAuth2Settings.AllowedClaims, name) {
			value, ok = available[name]
		}
		if ok && claimMatches(req, value) {
			result[name] = value
		}
	}
	return result
}
