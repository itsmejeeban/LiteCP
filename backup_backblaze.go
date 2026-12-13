package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/s3/manager"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

const backblazeProtocol = "b2"

var backblazeEndpointPattern = regexp.MustCompile(`^s3\.([a-z]{2}(?:-[a-z0-9]+)+)\.backblazeb2\.com$`)
var backblazeBucketPattern = regexp.MustCompile(`^[a-zA-Z0-9-]{6,63}$`)
var backblazeKeyIDPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)
var backblazeErrorCodePattern = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,64}$`)
var backblazeVersionPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,512}$`)

func normalizeBackblazeHost(host string) string {
	return strings.TrimSuffix(strings.TrimPrefix(strings.ToLower(strings.TrimSpace(host)), "https://"), "/")
}

func validateBackblazeDestination(d BackupDestination, passwordRequired bool) error {
	if len(d.Host) > 253 || !backblazeEndpointPattern.MatchString(d.Host) || d.Port != 443 {
		return errors.New("enter the Backblaze B2 regional S3 endpoint, such as s3.us-west-004.backblazeb2.com, on HTTPS port 443")
	}
	if !backblazeBucketPattern.MatchString(d.Bucket) {
		return errors.New("enter a Backblaze B2 bucket name containing 6 to 63 letters, numbers or hyphens")
	}
	if !backblazeKeyIDPattern.MatchString(d.Username) {
		return errors.New("enter a valid Backblaze B2 application key ID")
	}
	if !strings.HasPrefix(d.RemotePath, "/") || path.Clean(d.RemotePath) != d.RemotePath ||
		strings.ContainsAny(d.RemotePath, "\x00\r\n\\") || len(d.RemotePath) > 768 {
		return errors.New("enter a valid B2 object prefix without dot segments or backslashes")
	}
	if passwordRequired && d.PasswordCipher == "" {
		return errors.New("a Backblaze B2 application key is required")
	}
	return nil
}

func backblazeObject(d BackupDestination, local string, version string) (string, string) {
	key := strings.TrimPrefix(path.Join(d.RemotePath, filepath.Base(local)), "/")
	query := url.Values{"versionId": {version}}
	location := url.URL{Scheme: "https", Host: d.Host, Path: "/" + d.Bucket + "/" + key, RawQuery: query.Encode()}
	return key, location.String()
}

func newBackblazeClient(d BackupDestination, secret string) *s3.Client {
	region := backblazeEndpointPattern.FindStringSubmatch(d.Host)[1]
	return s3.New(s3.Options{
		Region:           region,
		UsePathStyle:     true,
		RetryMaxAttempts: 3,
		Credentials: aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
			return aws.Credentials{AccessKeyID: d.Username, SecretAccessKey: secret}, nil
		}),
		EndpointResolver: s3.EndpointResolverFromURL("https://" + d.Host),
		HTTPClient: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}},
	})
}

func backblazeError(action string, err error) error {
	var apiError interface{ ErrorCode() string }
	if errors.As(err, &apiError) && backblazeErrorCodePattern.MatchString(apiError.ErrorCode()) {
		return fmt.Errorf("Backblaze B2 %s failed (%s)", action, apiError.ErrorCode())
	}
	return fmt.Errorf("Backblaze B2 %s failed", action)
}

func testBackblazeConnection(ctx context.Context, d BackupDestination, secret string) error {
	prefix := strings.TrimPrefix(d.RemotePath, "/")
	if prefix != "" {
		prefix += "/"
	}
	_, err := newBackblazeClient(d, secret).ListObjectsV2(ctx, &s3.ListObjectsV2Input{
		Bucket: aws.String(d.Bucket), Prefix: aws.String(prefix), MaxKeys: 1,
	})
	if err != nil {
		return backblazeError("bucket access test", err)
	}
	return nil
}

func (s *System) uploadBackblazeBackup(ctx context.Context, d BackupDestination, local string) (string, error) {
	if s.demo {
		_, location := backblazeObject(d, local, "demo")
		return location, nil
	}
	key, _ := backblazeObject(d, local, "")
	secret, err := s.DecryptSecret(d.PasswordCipher)
	if err != nil {
		return "", errors.New("cannot read Backblaze B2 credentials; edit and save the destination")
	}
	file, err := os.Open(local)
	if err != nil {
		return "", err
	}
	defer file.Close()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	uploader := manager.NewUploader(newBackblazeClient(d, secret), func(options *manager.Uploader) {
		options.PartSize = 32 << 20
		options.Concurrency = 2
	})
	result, err := uploader.Upload(ctx, &s3.PutObjectInput{
		Bucket: aws.String(d.Bucket), Key: aws.String(key), Body: file,
	})
	if err != nil {
		return "", fmt.Errorf("local backup retained: %w", backblazeError("upload", err))
	}
	version := aws.ToString(result.VersionID)
	if !backblazeVersionPattern.MatchString(version) {
		return "", errors.New("local backup retained; Backblaze B2 did not identify the uploaded version")
	}
	_, location := backblazeObject(d, local, version)
	return location, nil
}

func (s *System) backblazeBackupOperation(ctx context.Context, d BackupDestination, b Backup, operation, local string) error {
	recorded, err := url.Parse(b.RemotePath)
	if err != nil {
		return errors.New("invalid recorded Backblaze B2 location")
	}
	version := recorded.Query().Get("versionId")
	key, location := backblazeObject(d, b.Path, version)
	if !backblazeVersionPattern.MatchString(version) || b.RemotePath != location {
		return errors.New("recorded remote location does not match the saved Backblaze B2 destination")
	}
	secret, err := s.DecryptSecret(d.PasswordCipher)
	if err != nil {
		return errors.New("cannot read Backblaze B2 credentials; edit and save the destination")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	client := newBackblazeClient(d, secret)
	bucket, objectKey := aws.String(d.Bucket), aws.String(key)
	versionID := aws.String(version)
	switch operation {
	case "stat", "remove":
		info, err := client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: bucket, Key: objectKey, VersionId: versionID})
		if err != nil {
			return backblazeError("object verification", err)
		}
		if info.ContentLength != b.Size {
			return errors.New("Backblaze B2 object size does not match the backup record")
		}
		if operation == "remove" {
			_, err = client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: bucket, Key: objectKey, VersionId: versionID})
			if err != nil {
				return backblazeError("object deletion", err)
			}
		}
	case "download":
		result, err := client.GetObject(ctx, &s3.GetObjectInput{Bucket: bucket, Key: objectKey, VersionId: versionID})
		if err != nil {
			return backblazeError("download", err)
		}
		defer result.Body.Close()
		if result.ContentLength != b.Size || b.Size < 0 {
			return errors.New("Backblaze B2 object size does not match the backup record")
		}
		file, err := os.OpenFile(local, os.O_WRONLY|os.O_TRUNC, 0600)
		if err != nil {
			return err
		}
		written, copyErr := io.Copy(file, io.LimitReader(result.Body, b.Size))
		closeErr := file.Close()
		if copyErr != nil || closeErr != nil || written != b.Size {
			return errors.New("Backblaze B2 backup download did not complete")
		}
	default:
		return errors.New("unsupported Backblaze B2 operation")
	}
	return nil
}
