CREATE FUNCTION dbo.desd_report_confidence(@value nvarchar(4000))
RETURNS float
AS
BEGIN
    -- Keep the same numeric characters used by the PostgreSQL report.
    DECLARE @position int = PATINDEX(N'%[^0-9.]%', COALESCE(@value, '') COLLATE Latin1_General_100_BIN2);
    WHILE @position > 0
    BEGIN
        SET @value = STUFF(@value, @position, 1, '');
        SET @position = PATINDEX(N'%[^0-9.]%', COALESCE(@value, '') COLLATE Latin1_General_100_BIN2);
    END;
    RETURN COALESCE(TRY_CONVERT(float, NULLIF(@value, '')), 0);
END;
