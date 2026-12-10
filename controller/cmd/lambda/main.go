// Command lambda adapts the Lifecycle Controller HTTP handler to AWS Lambda Function URLs.
package main

import (
	"context"
	"log"
	"os"

	"github.com/aws/aws-lambda-go/lambda"
	awsctrl "github.com/hosted-orca/controller/aws"
)

func main() {
	handler, err := awsctrl.NewControllerHandler(context.Background(), os.Getenv)
	if err != nil {
		log.Fatalf("Initialize Lifecycle Controller: %v", err)
	}
	lambda.Start(awsctrl.NewLambdaHandler(handler))
}
