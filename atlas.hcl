data "external_schema" "gorm" {
  program = [
    "go",
    "run",
    "-mod=mod",
    "./cmd/schema-loader",
  ]
}

env "gorm" {
  src = data.external_schema.gorm.url
  # scripts/atlas_dev.sh provides a throwaway dev database with the PostgreSQL
  # extensions the models use. Run Atlas through the Makefile schema targets.
  dev = getenv("ATLAS_DEV_URL")

  migration {
    dir    = "file://migrations"
    format = golang-migrate
  }

  format {
    migrate {
      diff = "{{ sql . \"  \" }}"
    }
  }
}
