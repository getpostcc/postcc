package platform

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"io"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/openpost/backend/internal/providerlimits"
)

func dribbbleTestAdapter(base string) *DribbbleAdapter {
	dribbble := NewDribbbleAdapter("client", "app-secret", "https://app.example/callback")
	dribbble.apiURL, dribbble.tokenURL = base, base+"/token"
	return dribbble
}

func dribbbleTestPicture(t *testing.T, width, height int) []byte {
	t.Helper()
	picture := image.NewRGBA(image.Rect(0, 0, width, height))
	for x := range width {
		for y := range height {
			picture.Set(x, y, color.RGBA{R: 200, G: 30, B: 60, A: 255})
		}
	}
	var out bytes.Buffer
	require.NoError(t, png.Encode(&out, picture))
	return out.Bytes()
}

func dribbbleShot(t *testing.T) (*PublishRequest, []UploadMediaRequest) {
	t.Helper()
	return &PublishRequest{Content: "A sketch", Settings: map[string]any{"title": "Red", "tags": []any{"#sketch", "indie dev"}, "low_profile": true}},
		[]UploadMediaRequest{{MimeType: "image/png", Reader: bytes.NewReader(dribbbleTestPicture(t, 800, 600))}}
}

//nolint:paralleltest // Swaps the package HTTP client.
func TestDribbbleConnectsOnlyAccountsThatCanPost(t *testing.T) {
	uploads := "true"
	dribbble := dribbbleTestAdapter(networkTestServer(t, map[string]http.HandlerFunc{
		"GET /user": func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, `{"id":1,"name":"Ana","login":"ana","avatar_url":"https://example.com/a.png","can_upload_shot":`+uploads+`}`)
		},
	}))
	profile, err := dribbble.GetProfile(t.Context(), "token")
	require.NoError(t, err)
	require.Equal(t, &UserProfile{ID: "1", Username: "ana", DisplayName: "Ana", AvatarURL: "https://example.com/a.png"}, profile)
	uploads = "false"
	_, err = dribbble.GetProfile(t.Context(), "token")
	require.ErrorIs(t, err, ErrDribbbleCannotUpload)
	// A connected account keeps its name and picture up to date all the same.
	_, err = dribbble.RefreshAccountMetadata(t.Context(), "token", AccountMetadataRequest{})
	require.NoError(t, err)
	require.False(t, dribbble.RefreshCapability().Supported, "its tokens do not expire")
}

//nolint:paralleltest // Swaps the package HTTP client.
func TestDribbbleShotIsPublishedOnceItCanBeSeen(t *testing.T) {
	var form map[string][]string
	var picture []byte
	location, shot := "/v2/shots/471756-Red", networkAnswer(http.StatusNotFound, `{"message":"Not found."}`)
	dribbble := dribbbleTestAdapter(networkTestServer(t, map[string]http.HandlerFunc{
		"POST /shots": func(w http.ResponseWriter, r *http.Request) {
			if err := r.ParseMultipartForm(1 << 20); err != nil {
				t.Errorf("form: %v", err)
				return
			}
			form = r.MultipartForm.Value
			file, header, err := r.FormFile("image")
			if err != nil || header.Filename != "shot.png" || header.Header.Get("Content-Type") != "image/png" {
				t.Errorf("picture: %v %v", header, err)
				return
			}
			picture, _ = io.ReadAll(file)
			w.Header().Set("Location", location)
			w.WriteHeader(http.StatusAccepted)
		},
		"GET /shots/471756": func(w http.ResponseWriter, r *http.Request) { shot(w, r) },
	}))
	req, media := dribbbleShot(t)
	pending, err := dribbble.PublishWithMedia(t.Context(), "token", "1", req, media)
	require.NoError(t, err)
	require.Equal(t, PublishSubmissionPending, pending.SubmissionState)
	require.Equal(t, "471756", pending.ProviderReference)
	require.Equal(t, map[string][]string{"title": {"Red"}, "description": {"A sketch"}, "tags[]": {"sketch", "indie dev"}, "low_profile": {"true"}}, form)
	require.Equal(t, dribbbleTestPicture(t, 800, 600), picture, "a picture of the right size is not touched")

	waiting, err := dribbble.ReconcilePublish(t.Context(), "token", "1", pending.ProviderReference)
	require.NoError(t, err)
	require.Equal(t, PublishSubmissionPending, waiting.SubmissionState)
	shot = networkAnswer(http.StatusInternalServerError, "")
	waiting, err = dribbble.ReconcilePublish(t.Context(), "token", "1", pending.ProviderReference)
	require.Error(t, err)
	require.Equal(t, PublishSubmissionPending, waiting.SubmissionState)
	shot = networkAnswer(http.StatusOK, `{"id":471756,"html_url":"https://dribbble.com/shots/471756-Red"}`)
	done, err := dribbble.ReconcilePublish(t.Context(), "token", "1", pending.ProviderReference)
	require.NoError(t, err)
	require.Equal(t, PublishSubmissionAccepted, done.SubmissionState)
	require.Equal(t, "471756", done.ExternalID)
	require.Equal(t, "https://dribbble.com/shots/471756-Red", done.ExternalURL)
	require.Equal(t, "https://dribbble.com/shots/471756", oauthNetworkContentURL(providerDribbble, "471756"))

	// Accepted without a name for the shot: nobody can tell, so never again by itself.
	location = ""
	req, media = dribbbleShot(t)
	unknown, err := dribbble.PublishWithMedia(t.Context(), "token", "1", req, media)
	require.ErrorContains(t, err, "no shot ID")
	require.Equal(t, PublishRetryNever, unknown.RetrySafety)
}

//nolint:paralleltest // Swaps the package HTTP client.
func TestDribbbleRefusalsAndLostAnswers(t *testing.T) {
	networkWriteTest{
		route: "POST /shots",
		publish: func(ctx context.Context, base string, req *PublishRequest) (PublishResult, error) {
			shot, media := dribbbleShot(t)
			req.Content, req.Settings = shot.Content, shot.Settings
			return dribbbleTestAdapter(base).PublishWithMedia(ctx, "token", "1", req, media)
		},
		expired:      `{"message":"Bad credentials."}`,
		limited:      `{"message":"API rate limit exceeded."}`,
		tooBig:       `{"message":"Validation failed.","errors":[{"attribute":"image","message":"file size must be less than 8 MB"}]}`,
		tooBigStatus: http.StatusUnprocessableEntity,
		afterTimeout: PublishRetryNever,
	}.run(t)
}

func TestDribbblePicturesGetOneOfTheTwoSizes(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ width, height, wantWidth, wantHeight int }{
		{400, 300, 400, 300}, {1600, 1200, 800, 600}, {1025, 768, 800, 600}, {640, 480, 400, 300},
	} {
		data, format, err := dribbblePicture(bytes.NewReader(dribbbleTestPicture(t, tc.width, tc.height)))
		require.NoError(t, err)
		require.Equal(t, "png", format)
		config, err := png.DecodeConfig(bytes.NewReader(data))
		require.NoError(t, err)
		require.Equal(t, []int{tc.wantWidth, tc.wantHeight}, []int{config.Width, config.Height})
	}
	_, _, err := dribbblePicture(bytes.NewReader(dribbbleTestPicture(t, 600, 600)))
	require.ErrorContains(t, err, "Crop it to 4:3")
	_, _, err = dribbblePicture(bytes.NewReader([]byte("%PDF-1.7")))
	require.ErrorContains(t, err, "JPEG, PNG and GIF")
	_, _, err = dribbblePicture(io.LimitReader(zeros{}, providerlimits.DribbbleImageMaxBytes+1))
	require.ErrorContains(t, err, "at most 8 MB")

	animation := gif.GIF{Delay: []int{1, 1}, Config: image.Config{Width: 1600, Height: 1200, ColorModel: color.Palette{color.Black}}}
	for range 2 {
		animation.Image = append(animation.Image, image.NewPaletted(image.Rect(0, 0, 1600, 1200), color.Palette{color.Black}))
	}
	var moving bytes.Buffer
	require.NoError(t, gif.EncodeAll(&moving, &animation))
	_, _, err = dribbblePicture(&moving)
	require.ErrorContains(t, err, "must be exactly 800 × 600 or 400 × 300")
}

func TestDribbbleAsksForWhatAShotNeeds(t *testing.T) {
	t.Parallel()
	dribbble := NewDribbbleAdapter("client", "app-secret", "https://app.example/callback")
	for problem, change := range map[string]func(*PublishRequest, *[]UploadMediaRequest){
		"needs a title":         func(req *PublishRequest, _ *[]UploadMediaRequest) { req.Settings = nil },
		"at most 64 characters": func(req *PublishRequest, _ *[]UploadMediaRequest) { req.Settings["title"] = string(make([]byte, 65)) },
		"at most 12 tags":       func(req *PublishRequest, _ *[]UploadMediaRequest) { req.Settings["tags"] = "a,b,c,d,e,f,g,h,i,j,k,l,m" },
		"exactly one picture":   func(_ *PublishRequest, media *[]UploadMediaRequest) { *media = append(*media, (*media)[0]) },
	} {
		req, media := dribbbleShot(t)
		change(req, &media)
		_, err := dribbble.PublishWithMedia(t.Context(), "token", "1", req, media)
		require.ErrorContains(t, err, problem)
	}
}
