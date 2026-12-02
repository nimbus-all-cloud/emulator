package aws

// KMS emulates key/alias lifecycle and authenticated symmetric
// Encrypt/Decrypt/GenerateDataKey calls over the native TrentService JSON
// protocol. Key material is durable and workspace-local but never copied into
// the generic resource registry or API metadata responses.

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
	"github.com/nimbus-all-cloud/emulator/pkg/gateway"
	"github.com/nimbus-all-cloud/emulator/pkg/workspacectx"
)

type kmsService struct{ svc }

func newKMS(d gateway.Deps) gateway.Service { return &kmsService{svc{deps: d}} }
func (s *kmsService) Provider() string      { return "aws" }
func (s *kmsService) Name() string          { return "kms" }
func (s *kmsService) Migrations() []db.Migration {
	return []db.Migration{{Name: "aws/kms/001_init", SQL: `
CREATE TABLE IF NOT EXISTS aws_kms_keys (
  workspace TEXT NOT NULL DEFAULT 'default', name TEXT NOT NULL,
  region TEXT NOT NULL DEFAULT '', attributes TEXT NOT NULL DEFAULT '{}',
  material TEXT NOT NULL, created_at TEXT, updated_at TEXT,
  PRIMARY KEY (workspace,name)
);
CREATE TABLE IF NOT EXISTS aws_kms_aliases (
  workspace TEXT NOT NULL DEFAULT 'default', name TEXT NOT NULL,
  target_key_id TEXT NOT NULL, created_at TEXT NOT NULL, updated_at TEXT NOT NULL,
  PRIMARY KEY (workspace,name)
);
`}}
}
func (s *kmsService) RegisterHTTP(mux *http.ServeMux) { mux.HandleFunc("POST /", s.serve) }

type kmsKey struct {
	ID       string
	Material []byte
	Metadata map[string]any
}

func (s *kmsService) serve(w http.ResponseWriter, r *http.Request) {
	body := map[string]any{}
	if err := readJSONBody(r, &body); err != nil {
		jsonError(w, http.StatusBadRequest, "ValidationException", "invalid JSON body")
		return
	}
	switch targetOp(r) {
	case "CreateKey":
		s.createKey(r.Context(), w, body)
	case "DescribeKey":
		s.describeKey(r.Context(), w, body)
	case "ListKeys":
		s.listKeys(r.Context(), w)
	case "EnableKey", "DisableKey", "ScheduleKeyDeletion", "CancelKeyDeletion":
		s.changeKeyState(r.Context(), w, body, targetOp(r))
	case "CreateAlias", "UpdateAlias":
		s.putAlias(r.Context(), w, body)
	case "DeleteAlias":
		s.deleteAlias(r.Context(), w, body)
	case "ListAliases":
		s.listAliases(r.Context(), w, body)
	case "Encrypt":
		s.encrypt(r.Context(), w, body)
	case "Decrypt":
		s.decrypt(r.Context(), w, body)
	case "ReEncrypt":
		s.reEncrypt(r.Context(), w, body)
	case "GenerateDataKey", "GenerateDataKeyWithoutPlaintext":
		s.generateDataKey(r.Context(), w, body, targetOp(r) == "GenerateDataKey")
	case "TagResource", "UntagResource", "ListResourceTags":
		s.tags(r.Context(), w, body, targetOp(r))
	default:
		jsonError(w, http.StatusBadRequest, "ValidationException", "unsupported KMS operation: "+targetOp(r))
	}
}

func (s *kmsService) keyARN(id string) string { return arn("kms", s.region(), "key/"+id) }

func (s *kmsService) createKey(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	id := uuid4()
	material := make([]byte, 32)
	_, _ = rand.Read(material)
	now := s.store().Now(ctx)
	metadata := map[string]any{
		"AWSAccountId": accountID, "KeyId": id, "Arn": s.keyARN(id),
		"CreationDate": float64(now.Unix()), "Enabled": true, "KeyState": "Enabled",
		"KeyUsage": stringOr(body["KeyUsage"], "ENCRYPT_DECRYPT"),
		"KeySpec":  stringOr(body["KeySpec"], stringOr(body["CustomerMasterKeySpec"], "SYMMETRIC_DEFAULT")),
		"Origin":   stringOr(body["Origin"], "AWS_KMS"), "KeyManager": "CUSTOMER",
		"Description": str(body["Description"]), "MultiRegion": valueOr(body["MultiRegion"], false),
		"Tags": valueOr(body["Tags"], []any{}),
	}
	attrs, _ := marshalJSON(metadata)
	if err := s.putPrimary(ctx, "aws_kms_keys", id, s.region(), attrs, []string{"material"}, []any{base64.StdEncoding.EncodeToString(material)}); err != nil {
		jsonError(w, http.StatusInternalServerError, "KMSInternalException", err.Error())
		return
	}
	s.register(ctx, "kms", "key", id, s.region(), metadata)
	writeJSON(w, http.StatusOK, map[string]any{"KeyMetadata": metadata})
}

func (s *kmsService) resolveKeyID(ctx context.Context, identifier string) string {
	identifier = strings.TrimSpace(identifier)
	if strings.HasPrefix(identifier, "alias/") || strings.Contains(identifier, ":alias/") {
		name := identifier
		if index := strings.Index(name, "alias/"); index >= 0 {
			name = name[index:]
		}
		var target string
		_ = s.store().DB().QueryRow(s.store().Rebind(`SELECT target_key_id FROM aws_kms_aliases WHERE workspace=? AND name=?`), workspacectx.From(ctx), name).Scan(&target)
		return target
	}
	if index := strings.LastIndex(identifier, "key/"); index >= 0 {
		return identifier[index+4:]
	}
	return identifier
}

func (s *kmsService) loadKey(ctx context.Context, identifier string) (*kmsKey, error) {
	id := s.resolveKeyID(ctx, identifier)
	var attrs, material string
	err := s.store().DB().QueryRow(s.store().Rebind(`SELECT attributes,material FROM aws_kms_keys WHERE workspace=? AND name=?`), workspacectx.From(ctx), id).Scan(&attrs, &material)
	if err != nil {
		return nil, err
	}
	decoded, err := base64.StdEncoding.DecodeString(material)
	if err != nil {
		return nil, err
	}
	metadata := map[string]any{}
	unmarshalJSON(attrs, &metadata)
	return &kmsKey{ID: id, Material: decoded, Metadata: metadata}, nil
}

func (s *kmsService) describeKey(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	key, err := s.loadKey(ctx, str(body["KeyId"]))
	if err != nil {
		jsonError(w, http.StatusBadRequest, "NotFoundException", "key not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"KeyMetadata": key.Metadata})
}

func (s *kmsService) listKeys(ctx context.Context, w http.ResponseWriter) {
	rows, err := s.listPrimary(ctx, "aws_kms_keys")
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "KMSInternalException", err.Error())
		return
	}
	keys := []any{}
	for _, row := range rows {
		keys = append(keys, map[string]any{"KeyId": row.Name, "KeyArn": s.keyARN(row.Name)})
	}
	writeJSON(w, http.StatusOK, map[string]any{"Keys": keys, "Truncated": false})
}

func (s *kmsService) saveKey(ctx context.Context, key *kmsKey) error {
	attrs, _ := marshalJSON(key.Metadata)
	if err := s.putPrimary(ctx, "aws_kms_keys", key.ID, s.region(), attrs, []string{"material"}, []any{base64.StdEncoding.EncodeToString(key.Material)}); err != nil {
		return err
	}
	s.register(ctx, "kms", "key", key.ID, s.region(), key.Metadata)
	return nil
}

func (s *kmsService) changeKeyState(ctx context.Context, w http.ResponseWriter, body map[string]any, operation string) {
	key, err := s.loadKey(ctx, str(body["KeyId"]))
	if err != nil {
		jsonError(w, http.StatusBadRequest, "NotFoundException", "key not found")
		return
	}
	switch operation {
	case "EnableKey":
		key.Metadata["Enabled"], key.Metadata["KeyState"] = true, "Enabled"
		delete(key.Metadata, "DeletionDate")
	case "DisableKey":
		key.Metadata["Enabled"], key.Metadata["KeyState"] = false, "Disabled"
	case "ScheduleKeyDeletion":
		days := intOf(body["PendingWindowInDays"])
		if days == 0 {
			days = 30
		}
		key.Metadata["Enabled"], key.Metadata["KeyState"] = false, "PendingDeletion"
		key.Metadata["DeletionDate"] = float64(s.store().Now(ctx).Add(time.Duration(days) * 24 * time.Hour).Unix())
	case "CancelKeyDeletion":
		key.Metadata["Enabled"], key.Metadata["KeyState"] = false, "Disabled"
		delete(key.Metadata, "DeletionDate")
	}
	if err := s.saveKey(ctx, key); err != nil {
		jsonError(w, http.StatusInternalServerError, "KMSInternalException", err.Error())
		return
	}
	response := map[string]any{}
	if operation == "ScheduleKeyDeletion" {
		response["KeyId"], response["DeletionDate"] = key.Metadata["KeyId"], key.Metadata["DeletionDate"]
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *kmsService) putAlias(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	name := str(body["AliasName"])
	if !strings.HasPrefix(name, "alias/") {
		jsonError(w, http.StatusBadRequest, "ValidationException", "AliasName must start with alias/")
		return
	}
	key, err := s.loadKey(ctx, str(body["TargetKeyId"]))
	if err != nil {
		jsonError(w, http.StatusBadRequest, "NotFoundException", "target key not found")
		return
	}
	now := s.nowTS(ctx)
	_, err = s.store().DB().Exec(s.store().Rebind(`INSERT INTO aws_kms_aliases(workspace,name,target_key_id,created_at,updated_at)
		VALUES(?,?,?,?,?) ON CONFLICT(workspace,name) DO UPDATE SET target_key_id=excluded.target_key_id,updated_at=excluded.updated_at`),
		workspacectx.From(ctx), name, key.ID, now, now)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "KMSInternalException", err.Error())
		return
	}
	s.register(ctx, "kms", "alias", name, s.region(), map[string]any{"AliasName": name, "AliasArn": arn("kms", s.region(), name), "TargetKeyId": key.ID})
	writeJSON(w, http.StatusOK, map[string]any{})
}

func (s *kmsService) deleteAlias(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	name := str(body["AliasName"])
	result, err := s.store().DB().Exec(s.store().Rebind(`DELETE FROM aws_kms_aliases WHERE workspace=? AND name=?`), workspacectx.From(ctx), name)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "KMSInternalException", err.Error())
		return
	}
	if count, _ := result.RowsAffected(); count == 0 {
		jsonError(w, http.StatusBadRequest, "NotFoundException", "alias not found")
		return
	}
	s.deregister(ctx, "kms", "alias", name)
	writeJSON(w, http.StatusOK, map[string]any{})
}

func (s *kmsService) listAliases(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	query := `SELECT name,target_key_id,created_at,updated_at FROM aws_kms_aliases WHERE workspace=?`
	args := []any{workspacectx.From(ctx)}
	if keyID := s.resolveKeyID(ctx, str(body["KeyId"])); keyID != "" {
		query += ` AND target_key_id=?`
		args = append(args, keyID)
	}
	query += ` ORDER BY name`
	rows, err := s.store().DB().Query(s.store().Rebind(query), args...)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "KMSInternalException", err.Error())
		return
	}
	defer rows.Close()
	aliases := []any{}
	for rows.Next() {
		var name, target, created, updated string
		if err := rows.Scan(&name, &target, &created, &updated); err != nil {
			jsonError(w, http.StatusInternalServerError, "KMSInternalException", err.Error())
			return
		}
		aliases = append(aliases, map[string]any{"AliasName": name, "AliasArn": arn("kms", s.region(), name), "TargetKeyId": target})
	}
	writeJSON(w, http.StatusOK, map[string]any{"Aliases": aliases, "Truncated": false})
}

type kmsEnvelope struct {
	KeyID      string `json:"key_id"`
	Nonce      string `json:"nonce"`
	Ciphertext string `json:"ciphertext"`
}

func encryptBytes(key *kmsKey, plaintext []byte) (string, error) {
	block, err := aes.NewCipher(key.Material)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	ciphertext := gcm.Seal(nil, nonce, plaintext, []byte(key.ID))
	raw, _ := json.Marshal(kmsEnvelope{KeyID: key.ID, Nonce: base64.StdEncoding.EncodeToString(nonce), Ciphertext: base64.StdEncoding.EncodeToString(ciphertext)})
	return base64.StdEncoding.EncodeToString(raw), nil
}

func decodeEnvelope(encoded string) (*kmsEnvelope, error) {
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, err
	}
	var envelope kmsEnvelope
	if err := json.Unmarshal(raw, &envelope); err != nil || envelope.KeyID == "" {
		return nil, errors.New("invalid ciphertext envelope")
	}
	return &envelope, nil
}

func (s *kmsService) decryptBytes(ctx context.Context, encoded string) ([]byte, *kmsKey, error) {
	envelope, err := decodeEnvelope(encoded)
	if err != nil {
		return nil, nil, err
	}
	key, err := s.loadKey(ctx, envelope.KeyID)
	if err != nil {
		return nil, nil, err
	}
	block, err := aes.NewCipher(key.Material)
	if err != nil {
		return nil, nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, nil, err
	}
	nonce, err := base64.StdEncoding.DecodeString(envelope.Nonce)
	if err != nil {
		return nil, nil, err
	}
	ciphertext, err := base64.StdEncoding.DecodeString(envelope.Ciphertext)
	if err != nil {
		return nil, nil, err
	}
	plaintext, err := gcm.Open(nil, nonce, ciphertext, []byte(key.ID))
	return plaintext, key, err
}

func (s *kmsService) encrypt(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	key, err := s.loadKey(ctx, str(body["KeyId"]))
	if err != nil {
		jsonError(w, http.StatusBadRequest, "NotFoundException", "key not found")
		return
	}
	if key.Metadata["KeyState"] != "Enabled" {
		jsonError(w, http.StatusBadRequest, "DisabledException", "key is not enabled")
		return
	}
	plaintext, err := base64.StdEncoding.DecodeString(str(body["Plaintext"]))
	if err != nil {
		jsonError(w, http.StatusBadRequest, "ValidationException", "Plaintext must be base64")
		return
	}
	ciphertext, err := encryptBytes(key, plaintext)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "KMSInternalException", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"CiphertextBlob": ciphertext, "KeyId": s.keyARN(key.ID), "EncryptionAlgorithm": "SYMMETRIC_DEFAULT"})
}

func (s *kmsService) decrypt(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	plaintext, key, err := s.decryptBytes(ctx, str(body["CiphertextBlob"]))
	if err != nil {
		jsonError(w, http.StatusBadRequest, "InvalidCiphertextException", "ciphertext could not be decrypted")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"Plaintext": base64.StdEncoding.EncodeToString(plaintext), "KeyId": s.keyARN(key.ID), "EncryptionAlgorithm": "SYMMETRIC_DEFAULT"})
}

func (s *kmsService) reEncrypt(ctx context.Context, w http.ResponseWriter, body map[string]any) {
	plaintext, _, err := s.decryptBytes(ctx, str(body["CiphertextBlob"]))
	if err != nil {
		jsonError(w, http.StatusBadRequest, "InvalidCiphertextException", "ciphertext could not be decrypted")
		return
	}
	destination, err := s.loadKey(ctx, str(body["DestinationKeyId"]))
	if err != nil {
		jsonError(w, http.StatusBadRequest, "NotFoundException", "destination key not found")
		return
	}
	ciphertext, err := encryptBytes(destination, plaintext)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "KMSInternalException", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"CiphertextBlob": ciphertext, "KeyId": s.keyARN(destination.ID), "DestinationEncryptionAlgorithm": "SYMMETRIC_DEFAULT"})
}

func (s *kmsService) generateDataKey(ctx context.Context, w http.ResponseWriter, body map[string]any, includePlaintext bool) {
	key, err := s.loadKey(ctx, str(body["KeyId"]))
	if err != nil {
		jsonError(w, http.StatusBadRequest, "NotFoundException", "key not found")
		return
	}
	length := intOf(body["NumberOfBytes"])
	if length == 0 {
		if str(body["KeySpec"]) == "AES_128" {
			length = 16
		} else {
			length = 32
		}
	}
	if length < 1 || length > 1024 {
		jsonError(w, http.StatusBadRequest, "ValidationException", "invalid data-key length")
		return
	}
	plaintext := make([]byte, length)
	_, _ = rand.Read(plaintext)
	ciphertext, err := encryptBytes(key, plaintext)
	if err != nil {
		jsonError(w, http.StatusInternalServerError, "KMSInternalException", err.Error())
		return
	}
	response := map[string]any{"CiphertextBlob": ciphertext, "KeyId": s.keyARN(key.ID)}
	if includePlaintext {
		response["Plaintext"] = base64.StdEncoding.EncodeToString(plaintext)
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *kmsService) tags(ctx context.Context, w http.ResponseWriter, body map[string]any, operation string) {
	key, err := s.loadKey(ctx, str(body["KeyId"]))
	if err != nil {
		jsonError(w, http.StatusBadRequest, "NotFoundException", "key not found")
		return
	}
	tags := asList(key.Metadata["Tags"])
	if operation == "TagResource" {
		tags = append(tags, asList(body["Tags"])...)
	} else if operation == "UntagResource" {
		remove := map[string]bool{}
		for _, item := range stringList(body["TagKeys"]) {
			remove[item] = true
		}
		filtered := []any{}
		for _, tag := range tags {
			if !remove[mapString(tag, "TagKey")] {
				filtered = append(filtered, tag)
			}
		}
		tags = filtered
	}
	key.Metadata["Tags"] = tags
	if err := s.saveKey(ctx, key); err != nil {
		jsonError(w, http.StatusInternalServerError, "KMSInternalException", err.Error())
		return
	}
	if operation == "ListResourceTags" {
		writeJSON(w, http.StatusOK, map[string]any{"Tags": tags, "Truncated": false})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{})
}
