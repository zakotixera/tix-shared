package protocol

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/zakotixera/tix-shared/clock"
	"github.com/zakotixera/tix-shared/errx"
	"github.com/zakotixera/tix-shared/id"
	"github.com/zakotixera/tix-shared/secret"
)

// Node authentication headers preventing tampering and replay between distributed nodes.
const (
	HeaderAuthNodeID    = "X-Tix-Auth-Node"
	HeaderAuthTimestamp = "X-Tix-Auth-Ts"
	HeaderAuthNonce     = "X-Tix-Auth-Nonce"
	HeaderAuthSignature = "X-Tix-Auth-Sig"
)

// SignNodeRequest signs an HTTP request from a distributed worker node using HMAC-SHA256
// over METHOD + PATH?QUERY + TIMESTAMP + NONCE + SHA256(BODY).
func SignNodeRequest(req *http.Request, body []byte, nodeID id.ID, sharedSecret secret.String, clk clock.Clock) error {
	if req == nil || nodeID.IsZero() || sharedSecret.IsEmpty() {
		return errx.New(errx.CodeInvalidArgument, "protocol: missing request, nodeID, or sharedSecret")
	}
	if clk == nil {
		clk = clock.Real()
	}
	ts := strconv.FormatInt(clk.Now().UTC().Unix(), 10)
	nonceBuf := make([]byte, 12)
	if _, err := rand.Read(nonceBuf); err != nil {
		return errx.Wrap(err, errx.CodeInternal, "protocol: generate nonce")
	}
	nonce := hex.EncodeToString(nonceBuf)
	sig := computeNodeMAC(req.Method, req.URL.RequestURI(), ts, nonce, nodeID.String(), body, sharedSecret.Expose())

	req.Header.Set(HeaderAuthNodeID, nodeID.String())
	req.Header.Set(HeaderAuthTimestamp, ts)
	req.Header.Set(HeaderAuthNonce, nonce)
	req.Header.Set(HeaderAuthSignature, hex.EncodeToString(sig))
	return nil
}

// VerifyNodeRequest authenticates a signed worker-node HTTP request within maxSkew window
// using lookupSecret(nodeID) to fetch the registered node's shared key.
func VerifyNodeRequest(
	req *http.Request,
	body []byte,
	maxSkew time.Duration,
	clk clock.Clock,
	lookupSecret func(nodeID id.ID) (secret.String, error),
) (id.ID, error) {
	if req == nil {
		return "", errx.New(errx.CodeInvalidArgument, "protocol: nil request")
	}
	if clk == nil {
		clk = clock.Real()
	}
	if maxSkew <= 0 {
		maxSkew = 60 * time.Second
	}

	rawNode := strings.TrimSpace(req.Header.Get(HeaderAuthNodeID))
	rawTs := strings.TrimSpace(req.Header.Get(HeaderAuthTimestamp))
	nonce := strings.TrimSpace(req.Header.Get(HeaderAuthNonce))
	rawSig := strings.TrimSpace(req.Header.Get(HeaderAuthSignature))

	if rawNode == "" || rawTs == "" || nonce == "" || rawSig == "" {
		return "", errx.New(errx.CodeUnauthenticated, "protocol: missing node authentication headers")
	}
	nodeID := id.ID(rawNode)
	if err := id.ValidatePrefix(nodeID, id.PrefixNode); err != nil {
		return "", errx.Wrap(err, errx.CodeUnauthenticated, "protocol: invalid node ID")
	}

	secUnix, err := strconv.ParseInt(rawTs, 10, 64)
	if err != nil {
		return "", errx.Wrap(err, errx.CodeUnauthenticated, "protocol: invalid auth timestamp")
	}
	reqTime := time.Unix(secUnix, 0)
	skew := clk.Now().Sub(reqTime)
	if skew < 0 {
		skew = -skew
	}
	if skew > maxSkew {
		return "", errx.New(errx.CodeUnauthenticated, "protocol: node request timestamp outside replay window")
	}

	gotSig, err := hex.DecodeString(rawSig)
	if err != nil {
		return "", errx.Wrap(err, errx.CodeUnauthenticated, "protocol: malformed hex signature")
	}

	nodeSecret, err := lookupSecret(nodeID)
	if err != nil || nodeSecret.IsEmpty() {
		return "", errx.New(errx.CodeUnauthenticated, "protocol: unknown or revoked node")
	}

	expectedSig := computeNodeMAC(req.Method, req.URL.RequestURI(), rawTs, nonce, nodeID.String(), body, nodeSecret.Expose())
	if !hmac.Equal(gotSig, expectedSig) {
		return "", errx.New(errx.CodeUnauthenticated, "protocol: invalid node request signature")
	}
	return nodeID, nil
}

func computeNodeMAC(method, requestURI, ts, nonce, nodeID string, body []byte, secretKey string) []byte {
	bodySum := sha256.Sum256(body)
	canonical := fmt.Sprintf("%s\n%s\n%s\n%s\n%s\n%x",
		strings.ToUpper(method), requestURI, nodeID, ts, nonce, bodySum)
	mac := hmac.New(sha256.New, []byte(secretKey))
	_, _ = mac.Write([]byte(canonical))
	return mac.Sum(nil)
}
