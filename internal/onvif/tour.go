package onvif

// Preset-tour facade (#1443): the native tier of the patrol feature. When a
// camera's PTZ node advertises PresetTour support the device itself walks
// the configured spots — dwell/transition timing lives on the camera, the
// tour survives NVR restarts, and no per-stop chatter crosses the wire.

import (
	"context"
	"errors"
	"fmt"
	"time"

	onvifgo "github.com/mickeyzzc/onvif-go/v2/onvif"
	"github.com/mickeyzzc/onvif-go/v2/ptz"
)

// ErrNoTourSupport reports that the device's PTZ node does not advertise the
// optional PresetTour facility — callers fall back to NVR-side patrol.
var ErrNoTourSupport = errors.New("onvif: device does not support preset tours")

// TourSpot is one configured stop of a native preset tour.
type TourSpot struct {
	PresetToken string
	StayTime    time.Duration
}

// TourController drives the ONVIF PresetTour facility of one camera.
type TourController interface {
	// Supported reports whether the PTZ node advertises PresetTour.
	Supported(ctx context.Context) (bool, error)
	// EnsureTour creates or reconfigures the named tour with the given
	// spots and returns its token. The tour is left stopped.
	EnsureTour(ctx context.Context, name string, spots []TourSpot) (string, error)
	// Start begins (or resumes, per the ONVIF schema which has no separate
	// Resume operation) the tour.
	Start(ctx context.Context, token string) error
	Pause(ctx context.Context, token string) error
	Stop(ctx context.Context, token string) error
}

// TourControllerImpl implements TourController on top of an onvif-go client.
type TourControllerImpl struct {
	client       *onvifgo.Client
	profileToken string
}

// NewTourController creates a TourController backed by an onvif-go client.
func NewTourController(client *onvifgo.Client, profileToken string) *TourControllerImpl {
	return &TourControllerImpl{client: client, profileToken: profileToken}
}

// Supported reports whether the device's (first) PTZ node advertises the
// optional PresetTour facility. Devices without the extension surface
// ErrNoTourSupport so the patrol falls back cleanly.
func (t *TourControllerImpl) Supported(ctx context.Context) (bool, error) {
	nodes, err := t.client.PTZ().GetNodes(ctx)
	if err != nil {
		return false, fmt.Errorf("get PTZ nodes: %w", err)
	}
	for _, n := range nodes {
		if n != nil && n.SupportedPresetTour != nil {
			return true, nil
		}
	}
	return false, ErrNoTourSupport
}

// EnsureTour creates the named tour when absent (the ONVIF create request
// carries no body) and then pushes the full configuration via
// ModifyPresetTour, which is idempotent for an existing tour.
func (t *TourControllerImpl) EnsureTour(ctx context.Context, name string, spots []TourSpot) (string, error) {
	if len(spots) == 0 {
		return "", fmt.Errorf("preset tour %q needs at least one spot", name)
	}
	svc := t.client.PTZ()

	token := ""
	tours, err := svc.GetPresetTours(ctx, t.profileToken)
	if err != nil {
		// Devices advertising PresetTour but faulting the list (broken
		// implementations) are treated as unsupported — the NVR tier takes
		// over rather than failing the patrol outright.
		return "", fmt.Errorf("%w: list preset tours: %w", ErrNoTourSupport, err)
	}
	for _, tour := range tours {
		if tour != nil && tour.Name == name {
			token = tour.Token
			break
		}
	}
	if token == "" {
		created, err := svc.CreatePresetTour(ctx, t.profileToken)
		if err != nil {
			return "", fmt.Errorf("%w: create preset tour: %w", ErrNoTourSupport, err)
		}
		token = created
	}

	tour := &ptz.PresetTour{
		Token:      token,
		Name:       name,
		AutoStart:  false,
		TourSpots:  make([]ptz.PresetTourSpot, 0, len(spots)),
		StartingCondition: ptz.PresetTourStartingCondition{
			Direction: ptz.PresetTourDirectionForward,
		},
	}
	for _, s := range spots {
		tour.TourSpots = append(tour.TourSpots, ptz.PresetTourSpot{
			PresetDetail: ptz.PresetTourPresetDetail{PresetToken: s.PresetToken},
			StayTime:     s.StayTime,
		})
	}
	if err := svc.ModifyPresetTour(ctx, t.profileToken, tour); err != nil {
		return "", fmt.Errorf("modify preset tour %q: %w", name, err)
	}
	return token, nil
}

// Start begins the tour. The ONVIF schema has no Resume operation — devices
// that pause with Pause resume on Start.
func (t *TourControllerImpl) Start(ctx context.Context, token string) error {
	return t.client.PTZ().OperatePresetTour(ctx, t.profileToken, token, ptz.PresetTourOperationStart)
}

func (t *TourControllerImpl) Pause(ctx context.Context, token string) error {
	return t.client.PTZ().OperatePresetTour(ctx, t.profileToken, token, ptz.PresetTourOperationPause)
}

func (t *TourControllerImpl) Stop(ctx context.Context, token string) error {
	return t.client.PTZ().OperatePresetTour(ctx, t.profileToken, token, ptz.PresetTourOperationStop)
}
