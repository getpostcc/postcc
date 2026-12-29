package platform

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"  // reads the size of a GIF
	_ "image/jpeg" // reads the size of a JPEG
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/disintegration/imaging"

	"github.com/openpost/backend/internal/imageorient"
	"github.com/openpost/backend/internal/providerlimits"
	"github.com/openpost/backend/internal/textutil"
)

// ErrDribbbleCannotUpload reports an account that Dribbble keeps from posting.
// Dribbble takes shots from players and teams only.
var ErrDribbbleCannotUpload = errors.New("this Dribbble account cannot upload shots")

// dribbbleShotDelay is the first wait for a shot Dribbble accepted. The server
// asks less often by itself when it takes longer.
const dribbbleShotDelay = 20 * time.Second

// DribbbleAdapter publishes shots.
// Ported from PostMovo, commit 3249c1e (see NOTICE.md).
type DribbbleAdapter struct {
	oauthNetworkApp
	apiURL string
}

func NewDribbbleAdapter(clientID, clientSecret, redirectURI string) *DribbbleAdapter {
	return &DribbbleAdapter{
		oauthNetworkApp: oauthNetworkApp{
			name: providerDribbble, clientID: clientID, clientSecret: clientSecret, redirectURI: redirectURI,
			authorizeURL: "https://dribbble.com/oauth/authorize", tokenURL: "https://dribbble.com/oauth/token",
			scopes: []string{"public", "upload"},
		},
		apiURL: "https://api.dribbble.com/v2",
	}
}

// RefreshCapability is off because Dribbble's tokens do not expire.
func (*DribbbleAdapter) RefreshCapability() RefreshCapability {
	return RefreshCapability{Supported: false, CredentialSource: RefreshCredentialNone}
}

func (d *DribbbleAdapter) profile(ctx context.Context, token string) (profile *UserProfile, uploads bool, err error) {
	body, err := DoRequest(ctx, http.MethodGet, d.apiURL+"/user", nil, bearerHeaders(token))
	if err != nil {
		return nil, false, fmt.Errorf("dribbble profile: %w", err)
	}
	var user struct {
		ID            int64  `json:"id"`
		Name          string `json:"name"`
		Login         string `json:"login"`
		AvatarURL     string `json:"avatar_url"`
		CanUploadShot *bool  `json:"can_upload_shot"`
	}
	if json.Unmarshal(body, &user) != nil || user.ID <= 0 {
		return nil, false, errors.New("dribbble returned no profile")
	}
	profile, err = oauthNetworkProfile(strconv.FormatInt(user.ID, 10), user.Login, user.Name, user.AvatarURL)
	return profile, user.CanUploadShot == nil || *user.CanUploadShot, err
}

// GetProfile refuses an account that could connect but never publish.
func (d *DribbbleAdapter) GetProfile(ctx context.Context, token string) (*UserProfile, error) {
	profile, uploads, err := d.profile(ctx, token)
	if err == nil && !uploads {
		return nil, ErrDribbbleCannotUpload
	}
	return profile, err
}

func (d *DribbbleAdapter) RefreshAccountMetadata(ctx context.Context, token string, _ AccountMetadataRequest) (*UserProfile, error) {
	profile, _, err := d.profile(ctx, token)
	return profile, err
}

func (*DribbbleAdapter) Publish(context.Context, string, string, *PublishRequest) (PublishResult, error) {
	return PublishResult{}, errors.New("a Dribbble shot needs one picture")
}

func (d *DribbbleAdapter) PublishWithMedia(ctx context.Context, token, _ string, req *PublishRequest, media []UploadMediaRequest) (PublishResult, error) {
	title := textutil.FirstNonEmpty(settingString(req.Settings, "title"), strings.TrimSpace(req.Title))
	tags := networkTags(req.Settings)
	switch {
	case title == "":
		return PublishResult{}, errors.New("a Dribbble shot needs a title")
	case utf8.RuneCountInString(title) > providerlimits.DribbbleMaxTitle:
		return PublishResult{}, fmt.Errorf("a Dribbble title takes at most %d characters", providerlimits.DribbbleMaxTitle)
	case len(tags) > providerlimits.DribbbleMaxTags:
		return PublishResult{}, fmt.Errorf("a Dribbble shot takes at most %d tags", providerlimits.DribbbleMaxTags)
	case len(media) != 1:
		return PublishResult{}, errors.New("a Dribbble shot needs exactly one picture")
	}
	picture, format, err := dribbblePicture(media[0].Reader)
	if err != nil {
		return PublishResult{}, err
	}
	fields := [][2]string{{"title", title}, {"description", strings.TrimSpace(req.Content)}}
	for _, tag := range tags {
		fields = append(fields, [2]string{"tags[]", tag})
	}
	if settingBool(req.Settings, "low_profile") {
		fields = append(fields, [2]string{"low_profile", "true"})
	}

	prepared := PublishResult{ProviderState: "create_shot", RetrySafety: PublishRetryNever}
	if err := req.BeginWrite(prepared); err != nil {
		return PublishResult{}, err
	}
	shot, err := d.createShot(ctx, token, picture, format, fields)
	if err != nil {
		return prepared, err
	}
	pending := pendingDribbbleShot(shot)
	return pending, req.Checkpoint(pending)
}

func (d *DribbbleAdapter) createShot(ctx context.Context, token string, picture []byte, format string, fields [][2]string) (string, error) {
	var form bytes.Buffer
	writer := multipart.NewWriter(&form)
	err := writeNetworkFormPart(writer, "image", "shot."+format, "image/"+format, bytes.NewReader(picture))
	for _, field := range fields {
		err = errors.Join(err, writer.WriteField(field[0], field[1]))
	}
	if err = errors.Join(err, writer.Close()); err != nil {
		return "", err
	}
	headers := bearerHeaders(token)
	headers[headerContentType] = writer.FormDataContentType()
	_, answer, err := sendProviderRequest(ctx, httpClient, http.MethodPost, d.apiURL+"/shots", &form, headers)
	if err != nil {
		return "", fmt.Errorf("dribbble shot: %w", err)
	}
	// Dribbble answers 202 and names the shot only in the Location header, as
	// ".../shots/471756" or ".../shots/471756-Its-title".
	shot, _, _ := strings.Cut(path.Base(answer.Get("Location")), "-")
	if !numericContent.MatchString(shot) {
		return "", errors.New("dribbble returned no shot ID")
	}
	return shot, nil
}

func pendingDribbbleShot(shot string) PublishResult {
	return PublishResult{
		SubmissionState: PublishSubmissionPending, ProviderState: "processing_shot", ProviderReference: shot,
		RetrySafety: PublishRetryReconcileOnly, ReconcileAfter: dribbbleShotDelay,
	}
}

// ReconcilePublish asks for a shot Dribbble accepted. It answers 404 until the
// shot is ready.
func (d *DribbbleAdapter) ReconcilePublish(ctx context.Context, token, _ string, shot string) (PublishResult, error) {
	if !numericContent.MatchString(shot) {
		return PublishResult{SubmissionState: PublishSubmissionRejected, RetrySafety: PublishRetryNever}, errors.New("dribbble shot: invalid reference")
	}
	body, err := DoRequest(ctx, http.MethodGet, d.apiURL+"/shots/"+shot, nil, bearerHeaders(token))
	var refused *HTTPError
	if errors.As(err, &refused) && refused.StatusCode == http.StatusNotFound {
		return pendingDribbbleShot(shot), nil
	}
	if err != nil {
		return pendingDribbbleShot(shot), fmt.Errorf("dribbble shot: %w", err)
	}
	var found struct {
		ID  json.Number `json:"id"`
		URL string      `json:"html_url"`
	}
	if json.Unmarshal(body, &found) != nil || found.ID.String() != shot {
		return pendingDribbbleShot(shot), errors.New("dribbble returned another shot")
	}
	result := AcceptedPublishResult(shot)
	result.ProviderState, result.ProviderReference = "published", shot
	result.ExternalURL = dribbbleContentURL(shot)
	if page, err := url.Parse(found.URL); err == nil && page.Scheme == "https" && page.Hostname() == "dribbble.com" {
		result.ExternalURL = found.URL
	}
	return result, nil
}

func dribbbleContentURL(shot string) string {
	if !numericContent.MatchString(shot) {
		return ""
	}
	return "https://dribbble.com/shots/" + shot
}

// dribbblePicture hands over a picture of an exact size as it is and scales a
// larger 4:3 picture down. The composer already refused every other size.
func dribbblePicture(reader io.Reader) (data []byte, format string, err error) {
	data, err = io.ReadAll(io.LimitReader(reader, providerlimits.DribbbleImageMaxBytes+1))
	if err != nil {
		return nil, "", fmt.Errorf("reading the Dribbble picture: %w", err)
	}
	if len(data) > providerlimits.DribbbleImageMaxBytes {
		return nil, "", errors.New("a Dribbble picture has at most 8 MB")
	}
	config, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, "", errors.New("dribbble takes JPEG, PNG and GIF pictures")
	}
	// A camera stores a turned picture sideways, with a note to turn it.
	turned := imageorient.Orientation(data) > 1
	width, height := imageorient.Apply(data, config.Width, config.Height)
	if problem := providerlimits.DribbblePictureProblem("image/"+format, width, height); problem != "" {
		return nil, "", errors.New(problem)
	}
	if providerlimits.DribbbleExactSize(width, height) && !turned {
		return data, format, nil
	}
	source, err := imaging.Decode(bytes.NewReader(data), imaging.AutoOrientation(true))
	if err != nil {
		return nil, "", errors.New("the Dribbble picture could not be read")
	}
	size := image.Pt(800, 600)
	if width < size.X {
		size = image.Pt(400, 300)
	}
	var out bytes.Buffer
	if err := png.Encode(&out, imaging.Fill(source, size.X, size.Y, imaging.Center, imaging.Lanczos)); err != nil {
		return nil, "", fmt.Errorf("scaling the Dribbble picture: %w", err)
	}
	return out.Bytes(), "png", nil
}
