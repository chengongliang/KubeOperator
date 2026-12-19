package encrypt

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"github.com/spf13/viper"
	"io"
)

func padding(plaintext []byte, blockSize int) []byte {
	padding := blockSize - len(plaintext)%blockSize
	padtext := bytes.Repeat([]byte{byte(padding)}, padding)
	return append(plaintext, padtext...)
}

func unPadding(origData []byte) ([]byte, error) {
	length := len(origData)
	if length == 0 {
		return nil, fmt.Errorf("invalid decrypted data: empty")
	}
	unpadding := int(origData[length-1])
	if unpadding == 0 || unpadding > length || unpadding > aes.BlockSize {
		return nil, fmt.Errorf("invalid padding size: %d", unpadding)
	}
	for i := length - unpadding; i < length; i++ {
		if origData[i] != byte(unpadding) {
			return nil, fmt.Errorf("invalid pkcs7 padding byte")
		}
	}
	return origData[:(length - unpadding)], nil
}

func aesDecrypt(key, crypted []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	blockSize := block.BlockSize()
	if len(crypted) == 0 || len(crypted)%blockSize != 0 {
		return nil, fmt.Errorf("ciphertext length %d is not a multiple of block size %d", len(crypted), blockSize)
	}
	blockMode := cipher.NewCBCDecrypter(block, key[:blockSize])
	origData := make([]byte, len(crypted))
	blockMode.CryptBlocks(origData, crypted)
	return unPadding(origData)
}

func aesEncryptWithSalt(key, plaintext []byte) ([]byte, error) {
	plaintext = padding(plaintext, aes.BlockSize)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	ciphertext := make([]byte, aes.BlockSize+len(plaintext))
	iv := ciphertext[0:aes.BlockSize]
	if _, err := io.ReadFull(rand.Reader, iv); err != nil {
		return nil, err
	}
	for i := 2; i < 8; i++ {
		iv[i] = 1
	}
	cbc := cipher.NewCBCEncrypter(block, iv)
	cbc.CryptBlocks(ciphertext[aes.BlockSize:], plaintext)
	return ciphertext, nil
}
func aesDecryptWithSalt(key, ciphertext []byte) ([]byte, error) {
	var block cipher.Block
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	if len(ciphertext) < 2*aes.BlockSize || len(ciphertext)%aes.BlockSize != 0 {
		return nil, fmt.Errorf("ciphertext length %d is invalid", len(ciphertext))
	}
	iv := ciphertext[:aes.BlockSize]
	encrypted := make([]byte, len(ciphertext)-aes.BlockSize)
	copy(encrypted, ciphertext[aes.BlockSize:])
	cbc := cipher.NewCBCDecrypter(block, iv)
	cbc.CryptBlocks(encrypted, encrypted)
	return unPadding(encrypted)
}

func StringEncrypt(text string) (string, error) {
	key := viper.GetString("encrypt.key")
	pass := []byte(text)
	xpass, err := aesEncryptWithSalt([]byte(key), pass)
	if err == nil {
		pass64 := base64.StdEncoding.EncodeToString(xpass)
		return pass64, err
	}
	return "", err
}

func StringDecrypt(text string) (string, error) {
	if text == "" {
		return "", nil
	}
	key := viper.GetString("encrypt.key")
	bytesPass, err := base64.StdEncoding.DecodeString(text)
	if err != nil {
		return "", err
	}
	if len(bytesPass) == 0 {
		return "", nil
	}
	var tpass []byte
	if isSaltPass(bytesPass) {
		tpass, err = aesDecryptWithSalt([]byte(key), bytesPass)
	} else {
		tpass, err = aesDecrypt([]byte(key), bytesPass)
	}
	if err == nil {
		result := string(tpass)
		return result, nil
	}
	return "", err
}

func isSaltPass(pass []byte) bool {
	if len(pass) < 8 {
		return false
	}
	for i := 2; i < 8; i++ {
		if pass[i] != 1 {
			return false
		}
	}
	return true
}
