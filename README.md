# Overengineered Image Upload API

An image upload and cataloging API, split into four Go services (gateway, catalog, blobstore, processor) backed by Postgres, MinIO and NATS.

## Requirements

Docker with the Compose plugin, and make. Go 1.26 is only needed if you want to run the tests locally.

## Run

    make up

This builds the images, runs the database migrations and starts everything. The API listens on http://localhost:8080, and the logs of all containers can be viewed in Dozzle at http://localhost:8888.

To stop the stack and delete its data:

    make down

## Try it

Upload a JPEG with some tags. The response contains the new record and its id.

    curl -F file=@photo.jpg -F 'tags={"camera":"X-T5"}' http://localhost:8080/v1/images

Read, list, update and delete records:

    curl http://localhost:8080/v1/images/ID
    curl 'http://localhost:8080/v1/images?tag=camera=X-T5'
    curl -X PATCH -H 'Content-Type: application/merge-patch+json' -d '{"tags":{"camera":"X100V"}}' http://localhost:8080/v1/images/ID
    curl -X DELETE http://localhost:8080/v1/images/ID

The full API is described in api/openapi.yaml. To read it in Swagger UI, run the command below and open http://localhost:8081.

    docker run --rm -p 8081:8080 -e SWAGGER_JSON=/spec/openapi.yaml -v "$PWD/api:/spec" swaggerapi/swagger-ui

Run make help to see the other targets, such as tests and code generation.
