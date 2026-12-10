package images

import (
	"bytes"
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	minio "github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

func processedImageStorage() (*minio.Client, string, *url.URL, error) {
	if driver := strings.TrimSpace(os.Getenv("STORAGE_DRIVER")); driver != "" && driver != "s3" {
		return nil, "", nil, errors.New("STORAGE_DRIVER phải là s3 để lưu ảnh sản phẩm lên MinIO.")
	}
	endpointValue := strings.TrimSpace(os.Getenv("S3_ENDPOINT"))
	publicValue := strings.TrimSpace(os.Getenv("S3_PUBLIC_URL"))
	bucket := strings.TrimSpace(os.Getenv("S3_BUCKET"))
	access := strings.TrimSpace(os.Getenv("S3_ACCESS_KEY"))
	secret := strings.TrimSpace(os.Getenv("S3_SECRET_KEY"))
	if endpointValue == "" || bucket == "" || access == "" || secret == "" {
		return nil, "", nil, errors.New("Thiếu cấu hình S3_ENDPOINT, S3_BUCKET hoặc thông tin truy cập MinIO trong .env.")
	}
	endpoint, err := url.Parse(endpointValue)
	if err != nil || endpoint.Host == "" || (endpoint.Scheme != "http" && endpoint.Scheme != "https") || endpoint.Path != "" {
		return nil, "", nil, errors.New("S3_ENDPOINT cần là địa chỉ HTTP(S) gốc của MinIO.")
	}
	publicBase := publicValue
	if publicBase == "" {
		publicBase = endpointValue
	}
	publicURLBase, err := url.Parse(publicBase)
	if err != nil || publicURLBase.Host == "" || (publicURLBase.Scheme != "http" && publicURLBase.Scheme != "https") {
		return nil, "", nil, errors.New("S3_PUBLIC_URL cần là địa chỉ HTTP(S) dùng để mở ảnh MinIO.")
	}
	region := strings.TrimSpace(os.Getenv("S3_REGION"))
	if region == "" {
		region = "us-east-1"
	}
	client, err := minio.New(endpoint.Host, &minio.Options{
		Creds: credentials.NewStaticV4(access, secret, ""), Secure: endpoint.Scheme == "https", Region: region,
	})
	if err != nil {
		return nil, "", nil, errors.New("Không tạo được kết nối MinIO từ cấu hình hiện tại.")
	}
	return client, bucket, publicURLBase, nil
}

func saveProcessedImage(ctx context.Context, site string, id int64, source string, body []byte) (string, string, error) {
	prefix := strings.Trim(strings.TrimSpace(os.Getenv("S3_PREFIX")), "/")
	if strings.Contains(prefix, "..") || strings.Contains(prefix, "\\") {
		return "", "", errors.New("S3_PREFIX không hợp lệ.")
	}
	client, bucket, publicURLBase, err := processedImageStorage()
	if err != nil {
		return "", "", err
	}
	key := filepath.ToSlash(filepath.Join(prefix, "processed-products", site, strconv.FormatInt(id, 10), galleryImageID(source)+".webp"))
	key = strings.TrimPrefix(key, "/")
	_, err = client.PutObject(ctx, bucket, key, bytes.NewReader(body), int64(len(body)), minio.PutObjectOptions{ContentType: "image/webp"})
	if err != nil {
		return "", "", errors.New("Không tải ảnh kết quả lên MinIO được. Kiểm tra bucket, quyền ghi và endpoint trong .env.")
	}
	segments := []string{url.PathEscape(bucket)}
	for _, part := range strings.Split(key, "/") {
		segments = append(segments, url.PathEscape(part))
	}
	publicURL := strings.TrimRight(publicURLBase.String(), "/") + "/" + strings.Join(segments, "/")
	return key, publicURL, nil
}
